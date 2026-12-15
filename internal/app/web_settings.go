package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func (a *App) revision() string {
	return codec.Digest(append([]byte(a.active.Load().hash), codec.JSON(a.overrides)...))
}
func (a *App) WebState() webui.State {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	o := a.overrides
	g := a.active.Load()
	return webui.State{Revision: a.revision(), Config: g.cfg, Catalogs: g.providerCatalogs(), Overrides: map[string]bool{"accounts": o.Accounts != nil, "outputs": o.Outputs != nil, "collection": o.Collection != nil, "storage": o.Storage != nil}}
}
func (a *App) adminDir() string { return a.active.Load().cfg.Storage.Path + ".web" }

func (a *App) SaveWebSettings(change webui.Change) error {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	old := a.active.Load()
	raw, e := a.readFile()
	if e != nil {
		return errors.New("无法读取启动配置")
	}
	if change.Revision != a.revision() || codec.Digest(raw) != old.hash {
		return webui.ErrConflict
	}
	next := a.overrides
	dir := filepath.Join(a.adminDir(), "secrets")
	secretPath := ""
	defer func() {
		if secretPath != "" {
			os.Remove(secretPath)
		}
	}()
	reset := change.Action == "reset"
	switch change.Section {
	case "accounts":
		if reset {
			next.Accounts = nil
			break
		}
		list := slices.Clone(old.cfg.Accounts)
		i := slices.IndexFunc(list, func(v config.Account) bool { return v.ID == change.ID })
		if change.Action == "delete" && i >= 0 {
			list = slices.Delete(list, i, i+1)
		} else {
			if change.Account == nil {
				return errors.New("缺少账号")
			}
			account := *change.Account
			if e = checkEdit(change.Action, change.ID, account.ID, i); e != nil {
				return e
			}
			var previous config.Account
			if i >= 0 {
				previous = list[i]
				if account.Products == nil {
					account.Products = previous.Products
				}
			}
			if e = validateCatalogSelection(&account); e != nil {
				return e
			}
			secretPath, e = accountCredential(dir, &account, previous, change.Credential)
			if e != nil {
				return e
			}
			if i < 0 {
				list = append(list, account)
			} else {
				list[i] = account
			}
		}
		next.Accounts = &list
	case "outputs":
		if reset {
			next.Outputs = nil
			break
		}
		list := slices.Clone(old.cfg.Outputs)
		i := slices.IndexFunc(list, func(v config.Destination) bool { return v.ID == change.ID })
		if change.Action == "delete" && i >= 0 {
			list = slices.Delete(list, i, i+1)
		} else {
			if change.Output == nil {
				return errors.New("缺少输出目的端")
			}
			output := *change.Output
			if e = checkEdit(change.Action, change.ID, output.ID, i); e != nil {
				return e
			}
			var previous config.Destination
			if i >= 0 {
				previous = list[i]
			}
			secretPath, e = outputCredential(dir, &output, previous, change.Credential)
			if e != nil {
				return e
			}
			if i < 0 {
				list = append(list, output)
			} else {
				list[i] = output
			}
		}
		next.Outputs = &list
	case "collection":
		if !reset && (change.Action != "update" || change.Collection == nil) {
			return errors.New("缺少采集策略")
		}
		next.Collection = nil
		if !reset {
			v := *change.Collection
			next.Collection = &v
		}
	case "storage":
		if !reset && (change.Action != "update" || change.Storage == nil) {
			return errors.New("缺少存储策略")
		}
		next.Storage = nil
		if !reset {
			v := *change.Storage
			v.Path = ""
			next.Storage = &v
		}
	default:
		return errors.New("未知配置类别")
	}
	cfg, e := resolveSavedSettings(raw, a.file, next)
	if e != nil {
		return e
	}
	if cfg.Listen != old.cfg.Listen || cfg.Storage.Path != old.cfg.Storage.Path || cfg.Database != old.cfg.Database {
		return errors.New("监听地址或数据库连接已修改，请重启")
	}
	if e = checkChangedCredentials(old.cfg, cfg); e != nil {
		return e
	}
	// Preserve operator-owned files, including any referenced by the bootstrap configuration.
	base, e := config.Parse(raw, a.file, validators)
	if e != nil {
		return e
	}
	managed := slices.Clone(a.overrides.Managed)
	if secretPath != "" {
		managed = append(managed, secretPath)
	}
	next.Managed = nil
	var retired []string
	refs := credentialRefs(cfg, base)
	for _, p := range managed {
		if refs[p] {
			next.Managed = append(next.Managed, p)
		} else if filepath.Dir(p) == dir {
			retired = append(retired, p)
		}
	}
	if e = a.store.SaveSettings(next); e != nil {
		return errors.New("保存本地设置失败")
	}
	a.overrides = next
	a.install(cfg, old.hash)
	secretPath = ""
	for _, p := range retired {
		os.Remove(p)
	}
	return nil
}

func checkEdit(action, requested, id string, index int) error {
	if requested == "" || requested != id {
		return errors.New("请输入稳定且唯一的 ID")
	}
	if action == "create" && index < 0 || action == "update" && index >= 0 {
		return nil
	}
	return errors.New("ID 已存在、已删除，或操作无效")
}
