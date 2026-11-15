package config

// 登录入口登记（文件化 provider 列表）的测试。
//
// 锁四件事：
//  1. **落盘往返**：存进去读出来一样；client_secret 不丢（这是它不用
//     OIDCProviderConfig 的唯一原因 —— 那个结构体 ClientSecret 的 json tag 是 "-"）
//  2. **合并规则**：登记文件按 id **覆盖** env 同 id 的条目，env 其余条目保留
//  3. **不继承别家的端点**：登记的条目给了自己的 issuer_url，
//     discovery_url 必须跟着自己走（踩过：继承来别家的 → 授权请求发错 Casdoor）
//  4. **降级不炸**：文件不存在/坏了 → 登录仍走 env，服务起得来

import (
	"os"
	"path/filepath"
	"testing"
)

func withTempRegistryFile(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oidc_providers.json")
	t.Setenv("OIDC_PROVIDERS_FILE", path)
}

func TestRegistryFileRoundTrip(t *testing.T) {
	withTempRegistryFile(t)

	recs := []OIDCProviderRecord{
		{ID: "zkju", DisplayName: "中科矩账号（457 生产机）", IssuerURL: "http://a:3012",
			ClientID: "cid-a", ClientSecret: "secret-a", Machine: "45732375", Org: "中科矩"},
		{ID: "edu", DisplayName: "教育账号（434 生产机）", IssuerURL: "http://b:3012",
			ClientID: "cid-b", ClientSecret: "secret-b"},
	}
	if err := SaveOIDCProviderRecords(recs); err != nil {
		t.Fatalf("保存失败: %v", err)
	}

	// 密钥必须落盘（文件权限 0600）
	info, err := os.Stat(OIDCProvidersFilePath())
	if err != nil {
		t.Fatalf("读文件信息失败: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("文件权限应为 0600（里面有 client_secret），实际 %o", perm)
	}

	loaded, err := LoadOIDCProviderRecords()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(loaded))
	}
	if loaded[0].ClientSecret != "secret-a" {
		t.Errorf("client_secret 丢了: %q", loaded[0].ClientSecret)
	}
	if loaded[0].Machine != "45732375" {
		t.Errorf("登记信息丢了: %q", loaded[0].Machine)
	}
}

func TestRegistryMissingFileIsNotError(t *testing.T) {
	withTempRegistryFile(t)
	recs, err := LoadOIDCProviderRecords()
	if err != nil {
		t.Fatalf("文件不存在不该是错误: %v", err)
	}
	if len(recs) != 0 {
		t.Errorf("没登记过应是空列表，实际 %d 条", len(recs))
	}
}

func TestRegistryBrokenFileReturnsError(t *testing.T) {
	withTempRegistryFile(t)
	if err := os.WriteFile(OIDCProvidersFilePath(), []byte("{不是 JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOIDCProviderRecords(); err == nil {
		t.Error("坏 JSON 应当报错（调用方据此降级到 env）")
	}
}

func TestRegistryRecordWithoutIDIsSkipped(t *testing.T) {
	withTempRegistryFile(t)
	if err := SaveOIDCProviderRecords([]OIDCProviderRecord{
		{ID: "  ", DisplayName: "没有 id 的条目"},
		{ID: "ok", DisplayName: "正常条目"},
	}); err != nil {
		t.Fatal(err)
	}
	recs, err := LoadOIDCProviderRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].ID != "ok" {
		t.Errorf("没 id 的条目应被跳过，实际 %d 条: %+v", len(recs), recs)
	}
}

// 合并：登记覆盖 env 同 id，env 其余保留。
func TestEffectiveProvidersRegistryOverridesEnvByID(t *testing.T) {
	withTempRegistryFile(t)

	cfg := &OIDCAuthConfig{
		Enable:       true,
		IssuerURL:    "http://single:3012",
		ClientID:     "single-cid",
		ClientSecret: "single-secret",
		Providers: []OIDCProviderConfig{
			{ID: "zkju", DisplayName: "env 里的中科矩", IssuerURL: "http://a:3012", ClientID: "env-cid"},
			{ID: "edu", DisplayName: "env 里的教育", IssuerURL: "http://b:3012", ClientID: "env-edu-cid"},
		},
	}
	if err := SaveOIDCProviderRecords([]OIDCProviderRecord{
		{ID: "zkju", DisplayName: "登记里的中科矩", IssuerURL: "http://a:3012",
			ClientID: "reg-cid", ClientSecret: "reg-secret"},
		{ID: "zhaoyun", DisplayName: "登记里的兆云", IssuerURL: "http://c:3012",
			ClientID: "reg-zy-cid", ClientSecret: "reg-zy-secret"},
	}); err != nil {
		t.Fatal(err)
	}

	got := cfg.EffectiveOIDCProviders()
	byID := map[string]OIDCProviderConfig{}
	for _, p := range got {
		byID[p.ID] = p
	}
	if len(got) != 3 {
		t.Fatalf("应有 3 个（env 2 + 登记 1 新，zkju 覆盖不算新增），实际 %d: %+v", len(got), byID)
	}
	if byID["zkju"].ClientID != "reg-cid" {
		t.Errorf("登记应覆盖 env 同 id 条目，实际 client_id=%q", byID["zkju"].ClientID)
	}
	if byID["zkju"].ClientSecret != "reg-secret" {
		t.Errorf("登记的密钥没生效: %q", byID["zkju"].ClientSecret)
	}
	if byID["edu"].ClientID != "env-edu-cid" {
		t.Errorf("env 里没被登记覆盖的条目应保留，实际 %q", byID["edu"].ClientID)
	}
	if byID["zhaoyun"].ClientID != "reg-zy-cid" {
		t.Errorf("登记的新条目没进来: %+v", byID["zhaoyun"])
	}
}

// 登记进来的条目给了自己的 issuer_url → discovery_url 必须跟着自己走，
// 不能继承单 provider（那是别家 Casdoor 的）。
func TestEffectiveProvidersRegistryDoesNotInheritForeignEndpoints(t *testing.T) {
	withTempRegistryFile(t)

	cfg := &OIDCAuthConfig{
		Enable:                true,
		IssuerURL:             "http://single:3012",
		DiscoveryURL:          "http://single:3012/.well-known/openid-configuration",
		AuthorizationEndpoint: "http://single:3012/login/oauth/authorize",
		TokenEndpoint:         "http://single:3012/api/login/oauth/access_token",
		ClientID:              "single-cid",
	}
	if err := SaveOIDCProviderRecords([]OIDCProviderRecord{
		{ID: "reg", DisplayName: "登记的入口", IssuerURL: "http://other:3012",
			ClientID: "reg-cid", ClientSecret: "reg-secret"},
	}); err != nil {
		t.Fatal(err)
	}

	got := cfg.EffectiveOIDCProviders()
	if len(got) != 1 {
		t.Fatalf("应有 1 个，实际 %d", len(got))
	}
	p := got[0]
	if p.DiscoveryURL != "http://other:3012/.well-known/openid-configuration" {
		t.Errorf("discovery_url 应跟着登记的 issuer_url 走，实际 %q", p.DiscoveryURL)
	}
	if p.AuthorizationEndpoint == "http://single:3012/login/oauth/authorize" {
		t.Error("authorization_endpoint 不能继承单 provider 的（那是别家 Casdoor）")
	}
	if p.TokenEndpoint == "http://single:3012/api/login/oauth/access_token" {
		t.Error("token_endpoint 不能继承单 provider 的")
	}
}

// 登记文件坏了 → 降级到 env，登录不能挂。
func TestEffectiveProvidersFallsBackToEnvOnBrokenFile(t *testing.T) {
	withTempRegistryFile(t)
	if err := os.WriteFile(OIDCProvidersFilePath(), []byte("{坏"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &OIDCAuthConfig{
		Enable: true, IssuerURL: "http://single:3012", ClientID: "single-cid",
		Providers: []OIDCProviderConfig{{ID: "env", IssuerURL: "http://e:3012", ClientID: "env-cid"}},
	}
	got := cfg.EffectiveOIDCProviders()
	if len(got) != 1 || got[0].ID != "env" {
		t.Errorf("登记文件坏了应降级到 env，实际 %+v", got)
	}
}

// 登记页的总账：登记文件 + env 的 provider 都要列出来，并标来源。
// 少了 env 的那些，页面就与登录页不一致（管理员会漏看）。
func TestOIDCProviderEntriesListsRegistryAndEnv(t *testing.T) {
	withTempRegistryFile(t)
	if err := SaveOIDCProviderRecords([]OIDCProviderRecord{
		{ID: "reg", DisplayName: "登记的", IssuerURL: "http://reg:3012",
			ClientID: "reg-cid", ClientSecret: "reg-secret", Org: "某机构", Machine: "123"},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &OIDCAuthConfig{
		Enable: true,
		Providers: []OIDCProviderConfig{
			{ID: "env", DisplayName: "env 的", IssuerURL: "http://env:3012",
				ClientID: "env-cid", ClientSecret: "env-secret"},
		},
	}
	entries := cfg.OIDCProviderEntries()
	if len(entries) != 2 {
		t.Fatalf("应有 2 条（登记 1 + env 1），实际 %d: %+v", len(entries), entries)
	}
	if entries[0].ID != "reg" || entries[0].Source != OIDCProviderSourceRegistry {
		t.Errorf("登记的条目应在最前且标 registry，实际 %+v", entries[0])
	}
	if entries[0].Org != "某机构" || entries[0].Machine != "123" {
		t.Errorf("登记信息没带上: %+v", entries[0])
	}
	if entries[1].ID != "env" || entries[1].Source != OIDCProviderSourceEnv {
		t.Errorf("env 的条目也要列出且标 env，实际 %+v", entries[1])
	}
	if !entries[1].HasSecret {
		t.Error("env 条目也应报出密钥已配置")
	}
}

// 登记覆盖 env 同 id → 总账里只出现一次，且以登记为准。
func TestOIDCProviderEntriesRegistryOverridesEnvByID(t *testing.T) {
	withTempRegistryFile(t)
	if err := SaveOIDCProviderRecords([]OIDCProviderRecord{
		{ID: "same", DisplayName: "登记版", IssuerURL: "http://a:3012",
			ClientID: "reg-cid", ClientSecret: "reg-secret"},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &OIDCAuthConfig{
		Enable: true,
		Providers: []OIDCProviderConfig{
			{ID: "same", DisplayName: "env 版", IssuerURL: "http://b:3012", ClientID: "env-cid"},
			{ID: "other", DisplayName: "另一个", IssuerURL: "http://c:3012", ClientID: "other-cid"},
		},
	}
	entries := cfg.OIDCProviderEntries()
	byID := map[string]OIDCProviderEntry{}
	for _, e := range entries {
		if _, dup := byID[e.ID]; dup {
			t.Errorf("id 重复: %s", e.ID)
		}
		byID[e.ID] = e
	}
	if len(entries) != 2 {
		t.Fatalf("应有 2 条，实际 %d: %+v", len(entries), entries)
	}
	if byID["same"].Source != OIDCProviderSourceRegistry {
		t.Errorf("同 id 应以登记为准（registry），实际 %q", byID["same"].Source)
	}
	if byID["same"].IssuerURL != "http://a:3012" {
		t.Errorf("同 id 应显示登记里的地址，实际 %q", byID["same"].IssuerURL)
	}
}

// 单 provider 部署（没配 providers 列表）→ 登录页那唯一一个按钮也要在总账里。
func TestOIDCProviderEntriesIncludesSingleProvider(t *testing.T) {
	withTempRegistryFile(t)
	cfg := &OIDCAuthConfig{
		Enable: true, IssuerURL: "http://single:3012", ClientID: "single-cid",
		ClientSecret: "single-secret", ProviderDisplayName: "组织账号",
	}
	entries := cfg.OIDCProviderEntries()
	if len(entries) != 1 {
		t.Fatalf("应有 1 条，实际 %d: %+v", len(entries), entries)
	}
	if entries[0].ID != "default" || entries[0].Source != OIDCProviderSourceEnv {
		t.Errorf("单 provider 应列为 default/env，实际 %+v", entries[0])
	}
	if entries[0].DisplayName != "组织账号" {
		t.Errorf("显示名应取 ProviderDisplayName，实际 %q", entries[0].DisplayName)
	}
}
