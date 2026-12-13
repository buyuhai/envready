// 本文件负责：设置页需要的维护能力——环境变量备份列表/还原、旧版本列表/清理。
// 边界：只操作用户级位置与 EnvRoot 下的版本目录；删除前必须确认不是当前版本。

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/buyuhai/envready/internal/app"
	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/envvar"
	"github.com/buyuhai/envready/internal/install"
	"github.com/buyuhai/envready/internal/logging"
)

// BackupItem 是一条环境变量备份。
type BackupItem struct {
	Name      string `json:"name"`
	Component string `json:"component"`
	CreatedAt string `json:"createdAt"`
}

// VersionItem 是一个已安装版本。
type VersionItem struct {
	Key         string `json:"key"`
	Version     string `json:"version"`
	Dir         string `json:"dir"`
	SizeBytes   int64  `json:"sizeBytes"`
	Active      bool   `json:"active"`
	Verified    bool   `json:"verified"`
	InstalledAt string `json:"installedAt"`
}

// Backups 返回环境变量备份列表（最新的在前）。
//
// 失败：备份目录读取失败。
func (s *Service) Backups() ([]BackupItem, error) {
	dir := s.core.cfg.BackupDir
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return make([]BackupItem, 0), nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取备份目录失败：%w", err)
	}

	type item struct {
		payload BackupItem
		at      time.Time
	}
	items := make([]item, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta struct {
			Component string    `json:"component"`
			CreatedAt time.Time `json:"created_at"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil || strings.TrimSpace(meta.Component) == "" {
			continue
		}
		at := meta.CreatedAt
		if at.IsZero() {
			if info, ierr := entry.Info(); ierr == nil {
				at = info.ModTime()
			}
		}
		items = append(items, item{
			payload: BackupItem{
				Name:      entry.Name(),
				Component: meta.Component,
				CreatedAt: at.Local().Format("2006-01-02 15:04"),
			},
			at: at,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.After(items[j].at) })

	out := make([]BackupItem, 0, len(items))
	for _, it := range items {
		out = append(out, it.payload)
	}
	return out, nil
}

// RestoreBackup 还原指定的环境变量备份。
//
// 失败：文件名不合法、备份不存在、安装任务正在进行、还原失败。
// 副作用：修改用户环境变量（Windows 注册表 / Unix rc 文件）。
func (s *Service) RestoreBackup(name string) error {
	base := strings.TrimSpace(name)
	if base == "" || base == "." || base == ".." ||
		base != filepath.Base(base) ||
		strings.ContainsAny(base, `/\`) ||
		strings.ContainsRune(base, 0) ||
		!strings.HasSuffix(strings.ToLower(base), ".json") {
		return fmt.Errorf("%w：备份文件名不合法", ErrInvalidOptions)
	}

	c := s.core
	c.mu.Lock()
	busy := c.active != nil
	c.mu.Unlock()
	if busy {
		return ErrBusy
	}

	path := filepath.Join(c.cfg.BackupDir, base)
	if err := envvar.RevertFile(path); err != nil {
		return err
	}
	c.history("已还原环境变量备份：" + base)
	c.logEvent(logging.Entry{
		Level:  logging.LevelWarn,
		Module: "ui",
		Action: "backup.restore",
		Result: "ok",
		Detail: "备份=" + base,
	})
	return nil
}

// Versions 返回 EnvRoot 下所有已安装版本及其占用空间。
//
// 失败：读取环境根失败、检测失败。
// 副作用：只读；会计算目录大小，组件很大时可能需要一点时间。
func (s *Service) Versions() ([]VersionItem, error) {
	c := s.core
	entries, err := os.ReadDir(c.cfg.EnvRoot)
	if errors.Is(err, os.ErrNotExist) {
		return make([]VersionItem, 0), nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取环境根失败：%w", err)
	}

	out := make([]VersionItem, 0)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		key := entry.Name()
		if err := component.ValidKey(key); err != nil {
			continue
		}

		activeVersion, activeErr := s.activeVersion(key)
		if activeErr != nil {
			return nil, activeErr
		}

		versions, err := os.ReadDir(filepath.Join(c.cfg.EnvRoot, key))
		if err != nil {
			continue
		}
		for _, v := range versions {
			if !v.IsDir() || strings.HasPrefix(v.Name(), ".") {
				continue
			}
			dir := filepath.Join(c.cfg.EnvRoot, key, v.Name())
			item := VersionItem{
				Key:       key,
				Version:   v.Name(),
				Dir:       dir,
				SizeBytes: dirSize(dir),
				Active:    v.Name() == activeVersion,
			}
			if rec, rerr := install.ReadRecord(dir); rerr == nil {
				item.Verified = rec.Verified
				if !rec.InstalledAt.IsZero() {
					item.InstalledAt = rec.InstalledAt.Local().Format("2006-01-02 15:04")
				}
			}
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}

// RemoveVersion 删除一个非当前使用的版本目录。
//
// 失败：参数不合法、版本正在使用、安装任务进行中、目录没有安装记录、删除失败。
// 副作用：删除 EnvRoot 下该版本的整个目录；不修改环境变量。
func (s *Service) RemoveVersion(key, version string) error {
	k := strings.TrimSpace(key)
	v := strings.TrimSpace(version)
	if err := component.ValidKey(k); err != nil {
		return fmt.Errorf("%w：%v", ErrInvalidOptions, err)
	}
	if err := safeVersionSegment(v); err != nil {
		return err
	}

	c := s.core
	c.mu.Lock()
	busy := c.active != nil
	c.mu.Unlock()
	if busy {
		return ErrBusy
	}

	active, err := s.activeVersion(k)
	if err != nil {
		return err
	}
	if active == v {
		return fmt.Errorf("版本 %s 正在使用，不能删除", v)
	}

	dir := filepath.Join(c.cfg.EnvRoot, k, v)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("版本目录不存在：%w", err)
	}
	if _, err := install.ReadRecord(dir); err != nil {
		return fmt.Errorf("%w：这个目录没有安装记录，不能从界面删除", ErrInvalidOptions)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("删除版本失败：%w", err)
	}

	c.history(fmt.Sprintf("已删除旧版本 %s %s", k, v))
	c.logEvent(logging.Entry{
		Level:     logging.LevelWarn,
		Module:    "ui",
		Action:    "version.remove",
		Component: k,
		Version:   v,
		Result:    "ok",
		Detail:    "目录=" + dir,
	})
	return nil
}

// activeVersion 返回某个组件当前的激活版本；检测失败时返回错误。
func (s *Service) activeVersion(key string) (string, error) {
	c := s.core
	st, err := app.Detect(context.Background(), app.DetectRequest{
		Key:       key,
		EnvRoot:   c.cfg.EnvRoot,
		PathValue: c.cfg.PathValue,
	})
	if err != nil {
		return "", fmt.Errorf("检测 %s 的激活版本失败：%w", key, err)
	}
	return st.ActiveVersion, nil
}

// safeVersionSegment 校验版本号可以作为单个目录名。
func safeVersionSegment(version string) error {
	v := strings.TrimSpace(version)
	switch {
	case v == "":
		return fmt.Errorf("%w：版本号不能为空", ErrInvalidOptions)
	case v == "." || v == "..":
		return fmt.Errorf("%w：版本号不合法", ErrInvalidOptions)
	case strings.ContainsAny(v, `/\`):
		return fmt.Errorf("%w：版本号不能包含路径分隔符", ErrInvalidOptions)
	case strings.ContainsRune(v, 0):
		return fmt.Errorf("%w：版本号不能包含 NUL 字符", ErrInvalidOptions)
	case filepath.IsAbs(v) || filepath.VolumeName(v) != "":
		return fmt.Errorf("%w：版本号不能是绝对路径", ErrInvalidOptions)
	}
	return nil
}

// dirSize 计算目录内普通文件的大小之和；读不到的文件跳过。
func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}
