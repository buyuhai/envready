// 本文件负责：界面设置的读取、保存与代理客户端构造。
// 边界：只持久化少量用户级设置；环境位置与目录只读展示，不做迁移。

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/buyuhai/envready/internal/logging"
)

// settingsFile 是落盘的设置。
type settingsFile struct {
	ProxyURL string `json:"proxyUrl"`
}

// SettingsView 是设置页需要的只读信息。
type SettingsView struct {
	ProxyURL  string `json:"proxyUrl"`
	EnvRoot   string `json:"envRoot"`
	BackupDir string `json:"backupDir"`
	LogsDir   string `json:"logsDir"`
}

// SettingsOptions 是前端能修改的设置。
type SettingsOptions struct {
	// ProxyURL 为空表示走系统默认（环境变量或直连）。
	ProxyURL string `json:"proxyUrl"`
}

// Settings 返回当前设置与环境位置（只读）。
func (s *Service) Settings() SettingsView {
	c := s.core
	c.settingsMu.RLock()
	proxy := c.settings.ProxyURL
	c.settingsMu.RUnlock()
	return SettingsView{
		ProxyURL:  proxy,
		EnvRoot:   c.cfg.EnvRoot,
		BackupDir: c.cfg.BackupDir,
		LogsDir:   c.cfg.LogsDir,
	}
}

// SaveSettings 校验并保存设置。
//
// 失败：代理地址不合法、设置文件写入失败。
// 副作用：写入 SettingsPath；后续下载与组件目录请求使用新的代理。
func (s *Service) SaveSettings(opts SettingsOptions) (SettingsView, error) {
	proxy := strings.TrimSpace(opts.ProxyURL)
	client, err := newHTTPClient(proxy)
	if err != nil {
		return SettingsView{}, fmt.Errorf("%w: %v", ErrInvalidOptions, err)
	}
	next := settingsFile{ProxyURL: proxy}
	if err := writeSettings(s.core.cfg.SettingsPath, next); err != nil {
		return SettingsView{}, err
	}

	c := s.core
	c.settingsMu.Lock()
	c.settings = next
	c.httpc = client
	c.settingsMu.Unlock()

	if proxy == "" {
		c.history("已清除代理设置")
	} else {
		c.history("已保存代理设置")
	}
	c.logEvent(logging.Entry{
		Level:  logging.LevelInfo,
		Module: "ui",
		Action: "settings.save",
		Result: "ok",
	})
	return s.Settings(), nil
}

// httpClient 返回当前 HTTP 客户端（不会为 nil）。
func (c *core) httpClient() *http.Client {
	c.settingsMu.RLock()
	client := c.httpc
	c.settingsMu.RUnlock()
	if client != nil {
		return client
	}
	return &http.Client{}
}

// loadSettings 读取设置文件；文件不存在时返回零值。
func loadSettings(path string) (settingsFile, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settingsFile{}, nil
	}
	if err != nil {
		return settingsFile{}, fmt.Errorf("读取设置失败：%w", err)
	}
	var sf settingsFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return settingsFile{}, fmt.Errorf("解析设置失败：%w", err)
	}
	sf.ProxyURL = strings.TrimSpace(sf.ProxyURL)
	return sf, nil
}

// writeSettings 原子写入设置文件。
func writeSettings(path string, sf settingsFile) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("设置文件路径为空")
	}
	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化设置失败：%w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建设置目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(dir, ".envready-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("写入设置失败：%w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入设置失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("写入设置失败：%w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("设置权限失败：%w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("保存设置失败：%w", err)
	}
	return nil
}

// newHTTPClient 按代理设置构造客户端；空代理时沿用系统代理。
func newHTTPClient(proxy string) (*http.Client, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	var tr *http.Transport
	if ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	if proxy == "" {
		tr.Proxy = http.ProxyFromEnvironment
	} else {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, fmt.Errorf("代理地址不合法：%v", err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, errors.New("代理地址必须以 http:// 或 https:// 开头")
		}
		if u.Host == "" {
			return nil, errors.New("代理地址缺少主机名")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr}, nil
}
