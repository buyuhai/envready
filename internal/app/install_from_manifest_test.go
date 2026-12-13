// 本文件负责：InstallFromManifest 的端到端测试（使用已加载的清单字节，不再读清单地址）。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// TestInstallFromManifestEndToEnd 清单来自调用方字节，后续安装链路与 Install 一致。
func TestInstallFromManifestEndToEnd(t *testing.T) {
	zipBytes := buildZip(t)
	sum := sha256.Sum256(zipBytes)
	hexSum := hex.EncodeToString(sum[:])

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	c := demoComponent(srv.URL, "demo.zip", int64(len(zipBytes)), hexSum)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("序列化清单失败：%v", err)
	}

	envRoot := filepath.Join(t.TempDir(), "envs")
	res, err := InstallFromManifest(context.Background(), InstallRequest{
		Key:       "demo",
		EnvRoot:   envRoot,
		Downloads: filepath.Join(t.TempDir(), "dl"),
		BackupDir: t.TempDir(),
		SkipEnv:   true,
		Client:    srv.Client(),
		Runner: func(context.Context, string, ...string) ([]byte, error) {
			return []byte("tool 1.0.0"), nil
		},
	}, raw)
	if err != nil {
		t.Fatalf("安装失败：%v", err)
	}
	if res.Dir == "" {
		t.Error("应返回安装目录")
	}
	if res.VerifyVersion != "1.0.0" {
		t.Errorf("自检版本 = %q", res.VerifyVersion)
	}
}

// TestInstallFromManifestRejectsEmpty 空清单必须在开始前失败。
func TestInstallFromManifestRejectsEmpty(t *testing.T) {
	if _, err := InstallFromManifest(context.Background(), InstallRequest{}, nil); err == nil {
		t.Fatal("空清单应报错")
	}
}
