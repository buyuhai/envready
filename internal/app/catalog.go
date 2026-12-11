// 本文件负责：加载组件目录（索引 + 按需加载组件清单），并校验来源与完整性。
// 边界：只做"读哪一份、读了什么、是否可信"的判断；不提供界面 DTO（由 ui 映射），
// 不负责安装（见 InstallFromManifest）。
//
// 三种来源：
//   - 空字符串：内置示例清单（assets/manifests，编译进二进制）；
//   - 本地路径：索引文件，组件清单相对索引所在目录解析；
//   - https 地址：索引文件，组件清单相对索引 URL 解析。
//
// 安全约束：索引里的组件清单路径必须是相对路径（拒绝绝对路径、盘符、冒号与 ..）；
// 索引提供了 manifest_sha256 时必须校验，不匹配即拒绝加载。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/buyuhai/envready/assets"
	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/manifest"
)

var (
	// ErrComponentNotFound 表示索引里没有请求的组件。
	ErrComponentNotFound = errors.New("清单里没有该组件")
	// ErrComponentUnsupported 表示该组件在当前清单里被标记为不可用。
	ErrComponentUnsupported = errors.New("该组件当前不可用")
	// ErrManifestChecksum 表示组件清单与索引里记录的哈希不一致。
	ErrManifestChecksum = errors.New("组件清单校验和不匹配")
)

// CatalogSourceKind 是目录来源的类型。
type CatalogSourceKind string

const (
	// CatalogSourceEmbedded 是编译进程序的内置示例清单。
	CatalogSourceEmbedded CatalogSourceKind = "embedded"
	// CatalogSourceFile 是本地文件索引。
	CatalogSourceFile CatalogSourceKind = "file"
	// CatalogSourceHTTPS 是在线索引。
	CatalogSourceHTTPS CatalogSourceKind = "https"
)

// CatalogSource 描述当前使用的是哪一份清单。
// 界面必须把来源显示出来（设计文档 04 的 4.8：兜底不能静默）。
type CatalogSource struct {
	Kind        CatalogSourceKind
	Description string
	UpdatedAt   string
	IsExample   bool
	Note        string
}

// Catalog 是一份已解析的组件索引与它的来源。
type Catalog struct {
	Index  *manifest.Index
	Source CatalogSource

	loader manifestLoader
}

// manifestLoader 按索引里的相对路径读取组件清单原始字节。
type manifestLoader func(ctx context.Context, rel string) ([]byte, error)

// LoadCatalog 加载组件索引。
//
// 参数 source 为空时使用内置示例清单；否则可以是本地路径或 https 地址。
// 失败：来源不合法（http 明文）、读取失败、索引内容不合法、超过大小上限。
// 副作用：可能发起一次或多次 HTTPS 请求；不写磁盘。
func LoadCatalog(ctx context.Context, source string, client *http.Client) (*Catalog, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	src := strings.TrimSpace(source)

	if src == "" {
		raw, err := fs.ReadFile(assets.Manifests, "manifests/index.json")
		if err != nil {
			return nil, fmt.Errorf("读取内置索引失败: %w", err)
		}
		loader := func(_ context.Context, rel string) ([]byte, error) {
			return fs.ReadFile(assets.Manifests, path.Join("manifests", rel))
		}
		return newCatalog(raw, CatalogSource{
			Kind:        CatalogSourceEmbedded,
			Description: "内置示例清单",
			IsExample:   true,
			Note:        "组件版本可能不是最新。",
		}, loader)
	}

	if strings.HasPrefix(src, "http://") {
		return nil, fmt.Errorf("%w: 不接受 http 明文地址", ErrManifestSource)
	}
	if strings.HasPrefix(src, "https://") {
		raw, err := loadManifest(ctx, src, client)
		if err != nil {
			return nil, err
		}
		base, err := url.Parse(src)
		if err != nil {
			return nil, fmt.Errorf("%w: 索引地址非法: %v", ErrManifestSource, err)
		}
		loader := func(ctx context.Context, rel string) ([]byte, error) {
			ref, err := url.Parse(rel)
			if err != nil {
				return nil, fmt.Errorf("解析组件清单地址失败: %w", err)
			}
			resolved := base.ResolveReference(ref)
			if resolved.Scheme != "https" {
				return nil, fmt.Errorf("%w: 组件清单必须使用 https", ErrManifestSource)
			}
			return loadManifest(ctx, resolved.String(), client)
		}
		return newCatalog(raw, CatalogSource{
			Kind:        CatalogSourceHTTPS,
			Description: "在线清单",
		}, loader)
	}

	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("读取清单索引失败: %w", err)
	}
	if len(raw) > maxManifestBytes {
		return nil, fmt.Errorf("清单索引超过大小上限（%d 字节）", maxManifestBytes)
	}
	baseDir := filepath.Dir(src)
	loader := func(_ context.Context, rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(baseDir, filepath.FromSlash(rel)))
	}
	return newCatalog(raw, CatalogSource{
		Kind:        CatalogSourceFile,
		Description: "本地清单",
	}, loader)
}

// newCatalog 解析索引并补全来源里的更新时间。
func newCatalog(raw []byte, source CatalogSource, loader manifestLoader) (*Catalog, error) {
	idx, err := manifest.ParseIndex(raw)
	if err != nil {
		return nil, err
	}
	source.UpdatedAt = idx.UpdatedAt
	return &Catalog{Index: idx, Source: source, loader: loader}, nil
}

// Component 按 key 加载并解析一个组件清单。
//
// 返回原始字节与解析后的组件：原始字节供安装使用，解析结果供界面展示。
// 失败：组件不存在、组件不可用、清单路径不安全、读取失败、哈希不符、清单不合法。
// 副作用：可能发起一次 HTTPS 请求。
func (c *Catalog) Component(ctx context.Context, key string) ([]byte, *component.Component, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	entry, ok := c.Index.Find(key)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s", ErrComponentNotFound, key)
	}
	if !entry.Supported {
		return nil, nil, fmt.Errorf("%w: %s", ErrComponentUnsupported, key)
	}
	if err := safeRelativeManifestPath(entry.Manifest); err != nil {
		return nil, nil, err
	}

	raw, err := c.loader(ctx, entry.Manifest)
	if err != nil {
		return nil, nil, fmt.Errorf("读取组件 %s 的清单失败: %w", key, err)
	}
	if len(raw) > maxManifestBytes {
		return nil, nil, fmt.Errorf("组件 %s 的清单超过大小上限（%d 字节）", key, maxManifestBytes)
	}
	if err := verifyManifestHash(raw, entry.ManifestSH); err != nil {
		return nil, nil, err
	}

	comp, err := manifest.ParseComponent(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("组件 %s 的清单不合法: %w", key, err)
	}
	if comp.Key != key {
		return nil, nil, fmt.Errorf("%w: 组件清单 key=%q 与索引 key=%q 不一致",
			manifest.ErrInvalidManifest, comp.Key, key)
	}
	return raw, comp, nil
}

// safeRelativeManifestPath 校验索引里的组件清单路径不会逃出索引所在位置。
//
// 失败：空路径、NUL、绝对路径、盘符、含冒号、或含 .. 的越界路径。
func safeRelativeManifestPath(p string) error {
	s := strings.TrimSpace(p)
	if s == "" {
		return fmt.Errorf("%w: 缺少 manifest 路径", manifest.ErrInvalidManifest)
	}
	if strings.ContainsRune(s, 0) {
		return fmt.Errorf("%w: manifest 路径含 NUL", manifest.ErrInvalidManifest)
	}
	unified := strings.ReplaceAll(s, `\`, "/")
	if path.IsAbs(unified) || filepath.IsAbs(s) || filepath.VolumeName(s) != "" || strings.ContainsRune(unified, ':') {
		return fmt.Errorf("%w: manifest 必须是相对路径：%q", manifest.ErrInvalidManifest, p)
	}
	cleaned := path.Clean(unified)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("%w: manifest 路径越界：%q", manifest.ErrInvalidManifest, p)
	}
	return nil
}

// verifyManifestHash 校验组件清单的 SHA-256；索引未提供哈希时跳过。
func verifyManifestHash(raw []byte, want string) error {
	w := strings.TrimSpace(want)
	if w == "" {
		return nil
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, w) {
		return fmt.Errorf("%w: 期望 %s，实际 %s", ErrManifestChecksum, w, got)
	}
	return nil
}
