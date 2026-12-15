package webui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/config"
)

func privateDir(dir string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	st, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("Web 管理目录仅允许运行用户访问")
	}
	return nil
}

func AccessKey(dir string) (string, error) {
	if e := privateDir(dir); e != nil {
		return "", e
	}
	path := filepath.Join(dir, "access-token")
	data, e := config.ReadSecretFile(path)
	if e == nil {
		key := strings.TrimSpace(string(data))
		decoded, e := hex.DecodeString(key)
		if e != nil || len(decoded) != 32 {
			return "", errors.New("管理口令文件内容无效")
		}
		return key, nil
	}
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		return "", errors.New("无法读取私有管理口令文件")
	}
	var token [32]byte
	if _, e = rand.Read(token[:]); e != nil {
		return "", e
	}
	key := hex.EncodeToString(token[:])
	// Link the finished private file into place without overwriting an existing key.
	temp, e := WriteSecret(dir, "access-", []byte(key+"\n"))
	if e != nil {
		return "", e
	}
	defer os.Remove(temp)
	if e = os.Link(temp, path); e != nil {
		return "", e
	}
	return key, nil
}

func WriteSecret(dir, prefix string, body []byte) (string, error) {
	if len(body) == 0 || len(body) > 65536 {
		return "", errors.New("凭证长度无效")
	}
	if e := privateDir(dir); e != nil {
		return "", e
	}
	f, e := os.CreateTemp(dir, prefix)
	if e != nil {
		return "", e
	}
	name := f.Name()
	if _, e = f.Write(body); e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		os.Remove(name)
		return "", e
	}
	return name, nil
}
