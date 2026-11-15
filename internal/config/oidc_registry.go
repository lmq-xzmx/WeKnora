package config

// 登录入口登记 —— 把「开发机 WeKnora 登录页挂哪些生产机的 Casdoor」
// 变成**可登记、可持久化、保存即生效**的数据。
//
// 为什么文件化：provider 列表原先只能靠 env（OIDC_AUTH_PROVIDERS_JSON），
// 加一台生产机 = 改 env + 重启后端，还得手改 JSON（错一个引号就静默失效）。
// 文件化之后，「登录入口登记」页面里增删改即可，保存完登录页下次请求
// 就多一个按钮 —— 不用改 env、不用重启。
//
// 文件路径：OIDC_PROVIDERS_FILE，默认 data/oidc_providers.json（相对工作目录）。
// 生产实例不写这个文件 → 行为与现在完全一致（纯 env，单 IdP）。
//
// 合并规则：登记文件里的条目按 id **覆盖** env 同 id 的条目，env 其余条目保留。
// 覆盖而不是追加，是为了让「在页面里改一个已用 env 配好的入口」也能生效。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OIDCProviderRecord 是一条登录入口的登记记录。
//
// 落盘用独立结构（不复用 OIDCProviderConfig）：后者 ClientSecret 的 json tag 是
// "-"（**故意不外泄**），用它落盘会把密钥丢掉。
type OIDCProviderRecord struct {
	ID           string `json:"id"`
	DisplayName  string `json:"display_name"`
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	// 以下是登记信息（给人看的，不参与登录）
	Machine string `json:"machine,omitempty"` // 机器号，如 43410253
	Org     string `json:"org,omitempty"`     // 机构名，如 顶师堂·教育
	Note    string `json:"note,omitempty"`    // 备注（Casdoor 应用名、回调约定等）
}

// toProviderConfig 转成登录链路用的 provider 配置。
func (r OIDCProviderRecord) toProviderConfig() OIDCProviderConfig {
	return OIDCProviderConfig{
		ID:           strings.TrimSpace(r.ID),
		DisplayName:  strings.TrimSpace(r.DisplayName),
		IssuerURL:    strings.TrimSpace(r.IssuerURL),
		ClientID:     strings.TrimSpace(r.ClientID),
		ClientSecret: strings.TrimSpace(r.ClientSecret),
	}
}

// OIDCProvidersFilePath 登记文件路径。
//
// OIDC_PROVIDERS_FILE 可覆盖（生产/开发各自一份）；默认 data/oidc_providers.json。
func OIDCProvidersFilePath() string {
	if p := strings.TrimSpace(os.Getenv("OIDC_PROVIDERS_FILE")); p != "" {
		return p
	}
	return filepath.Join("data", "oidc_providers.json")
}

// LoadOIDCProviderRecords 读登记文件。
//
// 文件不存在 → 空列表 + nil error（**不是错误**：没登记过就是没登记过）。
// 文件坏了 → 返回错误，调用方负责降级（登录仍走 env，不因登记坏掉而起不来）。
func LoadOIDCProviderRecords() ([]OIDCProviderRecord, error) {
	path := OIDCProvidersFilePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var recs []OIDCProviderRecord
	if err := json.Unmarshal(raw, &recs); err != nil {
		return nil, fmt.Errorf("解析登录入口登记文件 %s 失败: %w", path, err)
	}
	out := make([]OIDCProviderRecord, 0, len(recs))
	for _, r := range recs {
		if strings.TrimSpace(r.ID) == "" {
			continue // 没 id 的条目没法当按钮，跳过
		}
		out = append(out, r)
	}
	return out, nil
}

// SaveOIDCProviderRecords 写登记文件（原子写 + 0600）。
//
// 原子写：先写同目录的临时文件再 rename —— 避免写到一半被读到半个 JSON。
func SaveOIDCProviderRecords(recs []OIDCProviderRecord) error {
	path := OIDCProvidersFilePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if recs == nil {
		recs = []OIDCProviderRecord{}
	}
	raw, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".oidc_providers-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后这里是无害的清理
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// 文件里有 client_secret → 只给本人读写
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// 入口来源标记（登记页面用）。
const (
	// OIDCProviderSourceRegistry 来自登记文件 data/oidc_providers.json（页面可增删改）。
	OIDCProviderSourceRegistry = "registry"
	// OIDCProviderSourceEnv 来自 env 配置（页面不可删；编辑等于「登记接管」）。
	OIDCProviderSourceEnv = "env"
)

// OIDCProviderDefaultID 单 Casdoor 部署（没配 providers 列表）在总账里的标识。
//
// 保留字：登记一份 id=default **不会**覆盖单 provider（它不在 c.Providers 里），
// 只会让登录页多出一个重复按钮 —— 所以后端拒绝这个 id。
const OIDCProviderDefaultID = "default"

// OIDCProviderEntry 登记页面的一行：生效中的登录入口 + 它的来源。
//
// 不回显 client_secret，只给 has_secret（有没有配）。
type OIDCProviderEntry struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	IssuerURL   string `json:"issuer_url"`
	ClientID    string `json:"client_id"`
	HasSecret   bool   `json:"has_secret"`
	Machine     string `json:"machine,omitempty"`
	Org         string `json:"org,omitempty"`
	Note        string `json:"note,omitempty"`
	// Source: registry（页面登记的）或 env（环境变量配的）。
	Source string `json:"source"`
}

// OIDCProviderEntries 列出当前**生效中**的全部登录入口（含来源）。
//
// 为什么要把 env 的也列出来：登记页面是「这台部署的登录入口总账」。
// 只列登记文件的话，env 里配好的入口在页面上看不见，管理员会误以为
// 登录页只有登记的那几个 —— 页面与实际不一致比没有页面更危险。
//
// 规则：
//   - 登记文件里的条目排在前面（source=registry）
//   - env 的 providers 里没被登记覆盖的条目追加（source=env）
//   - 单 provider 部署（没配 providers 列表）时，把单 provider 也列一行
func (c *OIDCAuthConfig) OIDCProviderEntries() []OIDCProviderEntry {
	if c == nil {
		return nil
	}
	out := make([]OIDCProviderEntry, 0, len(c.Providers)+1)
	seen := map[string]bool{}

	if recs, err := LoadOIDCProviderRecords(); err == nil {
		for _, r := range recs {
			id := strings.TrimSpace(r.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, OIDCProviderEntry{
				ID:          id,
				DisplayName: r.DisplayName,
				IssuerURL:   r.IssuerURL,
				ClientID:    r.ClientID,
				HasSecret:   strings.TrimSpace(r.ClientSecret) != "",
				Machine:     r.Machine,
				Org:         r.Org,
				Note:        r.Note,
				Source:      OIDCProviderSourceRegistry,
			})
		}
	}

	for _, p := range c.NormalizeOIDCProviders() {
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, OIDCProviderEntry{
			ID:          p.ID,
			DisplayName: p.DisplayName,
			IssuerURL:   p.IssuerURL,
			ClientID:    p.ClientID,
			HasSecret:   strings.TrimSpace(p.ClientSecret) != "",
			Source:      OIDCProviderSourceEnv,
		})
	}

	// 单 provider 部署：登录页只有一个按钮，那它也得在总账里看得见
	if len(c.Providers) == 0 && strings.TrimSpace(c.IssuerURL) != "" && !seen[OIDCProviderDefaultID] {
		name := strings.TrimSpace(c.ProviderDisplayName)
		if name == "" {
			name = "默认 Casdoor"
		}
		out = append(out, OIDCProviderEntry{
			ID:          OIDCProviderDefaultID,
			DisplayName: name,
			IssuerURL:   c.IssuerURL,
			ClientID:    c.ClientID,
			HasSecret:   strings.TrimSpace(c.ClientSecret) != "",
			Source:      OIDCProviderSourceEnv,
		})
	}
	return out
}

// EffectiveOIDCProviders 返回「env 的 providers + 登记文件」合并后的 provider 列表。
//
// 合并后统一走一遍 NormalizeOIDCProviders —— 端点推导/继承规则只有这一处，
// 登记进来的条目因此和 env 配的条目**行为完全一致**
// （比如：登记的条目给了自己的 issuer_url，就不会继承单 provider 的别家端点）。
//
// 登记文件读不出来（坏了/没权限）→ 降级成只用 env，**不让登录挂掉**。
func (c *OIDCAuthConfig) EffectiveOIDCProviders() []OIDCProviderConfig {
	if c == nil {
		return nil
	}
	recs, err := LoadOIDCProviderRecords()
	if err != nil || len(recs) == 0 {
		return c.NormalizeOIDCProviders()
	}
	merged := make([]OIDCProviderConfig, 0, len(c.Providers)+len(recs))
	indexByID := map[string]int{}
	for _, p := range c.Providers {
		if p.ID != "" {
			indexByID[p.ID] = len(merged)
		}
		merged = append(merged, p)
	}
	for _, r := range recs {
		p := r.toProviderConfig()
		if idx, ok := indexByID[r.ID]; ok {
			merged[idx] = p // 登记覆盖 env 同 id
			continue
		}
		indexByID[r.ID] = len(merged)
		merged = append(merged, p)
	}
	tmp := *c
	tmp.Providers = merged
	return tmp.NormalizeOIDCProviders()
}
