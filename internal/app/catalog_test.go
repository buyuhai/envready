// 本文件负责：组件目录的加载、相对路径解析、来源标记与完整性校验测试。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/buyuhai/envready/internal/manifest"
)

// testCatalogData 生成一份索引与组件清单的原始字节。
func testCatalogData(t *testing.T, hashOverride string) (indexRaw, compRaw []byte) {
	t.Helper()
	comp := demoComponent("https://example.com/dl/", "demo.zip", 1, "")
	compRaw, err := json.Marshal(comp)
	if err != nil {
		t.Fatalf("序列化组件清单失败：%v", err)
	}

	sum := sha256.Sum256(compRaw)
	hash := hex.EncodeToString(sum[:])
	if hashOverride != "" {
		hash = hashOverride
	}
	idx := manifest.Index{
		Schema:    1,
		UpdatedAt: "2026-12-11T00:00:00Z",
		Components: []manifest.IndexEntry{
			{
				Key:        "demo",
				Name:       "Demo",
				Category:   "demo",
				Summary:    "demo",
				Manifest:   "demo.json",
				ManifestSH: hash,
				Supported:  true,
			},
		},
	}
	indexRaw, err = json.Marshal(idx)
	if err != nil {
		t.Fatalf("序列化索引失败：%v", err)
	}
	return indexRaw, compRaw
}

// writeTestCatalog 把索引与组件清单写进临时目录，返回索引路径。
func writeTestCatalog(t *testing.T, hashOverride string) string {
	t.Helper()
	indexRaw, compRaw := testCatalogData(t, hashOverride)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.json"), compRaw, 0o644); err != nil {
		t.Fatalf("写组件清单失败：%v", err)
	}
	indexPath := filepath.Join(dir, "index.json")
	if err := os.WriteFile(indexPath, indexRaw, 0o644); err != nil {
		t.Fatalf("写索引失败：%v", err)
	}
	return indexPath
}

// TestLoadCatalogEmbedded 内置示例清单应可加载，且组件清单哈希匹配。
func TestLoadCatalogEmbedded(t *testing.T) {
	cat, err := LoadCatalog(context.Background(), "", nil)
	if err != nil {
		t.Fatalf("加载内置目录失败：%v", err)
	}
	if cat.Source.Kind != CatalogSourceEmbedded || !cat.Source.IsExample {
		t.Errorf("来源标记不符：%+v", cat.Source)
	}
	if cat.Source.Description == "" || cat.Source.Note == "" || cat.Source.UpdatedAt == "" {
		t.Errorf("来源说明不完整：%+v", cat.Source)
	}
	if len(cat.Index.Components) != 2 {
		t.Fatalf("内置组件数 = %d，期望 2", len(cat.Index.Components))
	}

	raw, comp, err := cat.Component(context.Background(), "mingw")
	if err != nil {
		t.Fatalf("读取内置 mingw 失败：%v", err)
	}
	if comp.Key != "mingw" || len(raw) == 0 {
		t.Errorf("组件内容不符：key=%q len=%d", comp.Key, len(raw))
	}
}

// TestLoadCatalogFile 本地索引按所在目录解析组件清单。
func TestLoadCatalogFile(t *testing.T) {
	indexPath := writeTestCatalog(t, "")
	_, compRaw := testCatalogData(t, "")

	cat, err := LoadCatalog(context.Background(), indexPath, nil)
	if err != nil {
		t.Fatalf("加载本地目录失败：%v", err)
	}
	if cat.Source.Kind != CatalogSourceFile || cat.Source.IsExample {
		t.Errorf("来源标记不符：%+v", cat.Source)
	}

	raw, comp, err := cat.Component(context.Background(), "demo")
	if err != nil {
		t.Fatalf("读取组件失败：%v", err)
	}
	if string(raw) != string(compRaw) {
		t.Error("读取到的组件清单与写入内容不一致")
	}
	if comp.Key != "demo" {
		t.Errorf("组件 key = %q", comp.Key)
	}
}

// TestLoadCatalogHTTPS 在线索引按 URL 相对路径解析组件清单。
func TestLoadCatalogHTTPS(t *testing.T) {
	indexRaw, compRaw := testCatalogData(t, "")

	mux := http.NewServeMux()
	mux.HandleFunc("/index.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(indexRaw)
	})
	mux.HandleFunc("/demo.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(compRaw)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	cat, err := LoadCatalog(context.Background(), srv.URL+"/index.json", srv.Client())
	if err != nil {
		t.Fatalf("加载在线目录失败：%v", err)
	}
	if cat.Source.Kind != CatalogSourceHTTPS {
		t.Errorf("来源标记 = %q", cat.Source.Kind)
	}
	if _, comp, err := cat.Component(context.Background(), "demo"); err != nil || comp.Key != "demo" {
		t.Errorf("读取在线组件失败：comp=%+v err=%v", comp, err)
	}
}

// TestLoadCatalogRejectsHTTP 清单只允许 https 或本地路径。
func TestLoadCatalogRejectsHTTP(t *testing.T) {
	if _, err := LoadCatalog(context.Background(), "http://example.com/index.json", nil); !errors.Is(err, ErrManifestSource) {
		t.Errorf("期望 ErrManifestSource，得到 %v", err)
	}
}

// TestComponentChecksumMismatch 索引哈希不符时必须拒绝。
func TestComponentChecksumMismatch(t *testing.T) {
	indexPath := writeTestCatalog(t, strings.Repeat("0", 64))
	cat, err := LoadCatalog(context.Background(), indexPath, nil)
	if err != nil {
		t.Fatalf("加载目录失败：%v", err)
	}
	if _, _, err := cat.Component(context.Background(), "demo"); !errors.Is(err, ErrManifestChecksum) {
		t.Errorf("期望 ErrManifestChecksum，得到 %v", err)
	}
}

// TestComponentNotFoundAndUnsupported 覆盖不存在与不可用两种状态。
func TestComponentNotFoundAndUnsupported(t *testing.T) {
	indexPath := writeTestCatalog(t, "")
	cat, err := LoadCatalog(context.Background(), indexPath, nil)
	if err != nil {
		t.Fatalf("加载目录失败：%v", err)
	}
	if _, _, err := cat.Component(context.Background(), "missing"); !errors.Is(err, ErrComponentNotFound) {
		t.Errorf("期望 ErrComponentNotFound，得到 %v", err)
	}

	unsupported := &Catalog{
		Index: &manifest.Index{Components: []manifest.IndexEntry{
			{Key: "demo", Name: "Demo", Manifest: "demo.json", Supported: false},
		}},
		loader: func(context.Context, string) ([]byte, error) {
			t.Error("不可用组件不应读取清单")
			return nil, nil
		},
	}
	if _, _, err := unsupported.Component(context.Background(), "demo"); !errors.Is(err, ErrComponentUnsupported) {
		t.Errorf("期望 ErrComponentUnsupported，得到 %v", err)
	}
}

// TestCatalogRejectsUnsafeManifestPath 索引里的清单路径不能逃出索引所在位置。
func TestCatalogRejectsUnsafeManifestPath(t *testing.T) {
	cases := []string{
		"../evil.json",
		"/etc/passwd",
		`C:\evil.json`,
		"a:b.json",
	}
	for _, p := range cases {
		cat := &Catalog{
			Index: &manifest.Index{Components: []manifest.IndexEntry{
				{Key: "demo", Name: "Demo", Manifest: p, Supported: true},
			}},
			loader: func(context.Context, string) ([]byte, error) {
				t.Error("不安全的路径不应调用 loader")
				return nil, nil
			},
		}
		if _, _, err := cat.Component(context.Background(), "demo"); !errors.Is(err, manifest.ErrInvalidManifest) {
			t.Errorf("路径 %q：期望 ErrInvalidManifest，得到 %v", p, err)
		}
	}
}
