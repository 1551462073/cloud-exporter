package app

import (
	"errors"
	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/webui"
	"strings"
)

func accountCredential(dir string, a *config.Account, old config.Account, c *webui.Credential) (string, error) {
	if c == nil {
		return "", errors.New("请选择账号凭证来源")
	}
	switch c.Mode {
	case "keep":
		if old.ID == "" {
			return "", errors.New("新账号需要凭证")
		}
		a.CredentialFile, a.AKEnv, a.SKEnv, a.TokenEnv = old.CredentialFile, old.AKEnv, old.SKEnv, old.TokenEnv
	case "env":
		a.CredentialFile = ""
	case "file":
		a.AKEnv, a.SKEnv, a.TokenEnv = "", "", ""
		if a.CredentialFile == "" {
			return "", errors.New("请输入凭证文件路径")
		}
	case "inline":
		if c.AccessKey == "" || c.SecretKey == "" {
			return "", errors.New("请填写 Access Key 和 Secret Key")
		}
		file, e := webui.WriteSecret(dir, "bcm-", codec.JSON(map[string]string{"accessKeyId": c.AccessKey, "secretAccessKey": c.SecretKey, "sessionToken": c.SessionToken}))
		if e != nil {
			return "", e
		}
		a.CredentialFile = file
		a.AKEnv, a.SKEnv, a.TokenEnv = "", "", ""
		return file, nil
	default:
		return "", errors.New("未知凭证来源")
	}
	return "", nil
}
func outputCredential(dir string, d *config.Destination, old config.Destination, c *webui.Credential) (string, error) {
	if c == nil {
		return "", errors.New("请选择推送认证方式")
	}
	switch c.Mode {
	case "keep":
		if old.ID == "" {
			return "", errors.New("新目的端需要指定认证方式")
		}
		d.TokenEnv, d.TokenFile = old.TokenEnv, old.TokenFile
	case "none":
		d.TokenEnv, d.TokenFile = "", ""
	case "env":
		d.TokenFile = ""
		if d.TokenEnv == "" {
			return "", errors.New("请输入环境变量名")
		}
	case "file":
		d.TokenEnv = ""
		if d.TokenFile == "" {
			return "", errors.New("请输入令牌文件路径")
		}
	case "inline":
		if strings.TrimSpace(c.Bearer) == "" {
			return "", errors.New("请输入推送令牌")
		}
		file, e := webui.WriteSecret(dir, "dest-", []byte(c.Bearer))
		if e != nil {
			return "", e
		}
		d.TokenEnv, d.TokenFile = "", file
		return file, nil
	default:
		return "", errors.New("未知推送认证方式")
	}
	return "", nil
}
func credentialRefs(configs ...*config.Config) map[string]bool {
	refs := map[string]bool{}
	for _, c := range configs {
		for _, a := range c.Accounts {
			refs[a.CredentialFile] = true
		}
		for _, d := range c.Outputs {
			refs[d.TokenFile] = true
		}
	}
	return refs
}
