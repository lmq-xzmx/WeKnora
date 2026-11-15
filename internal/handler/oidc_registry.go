package handler

// 登录入口登记（admin only）。
//
// 「开发机 WeKnora 的登录页要挂哪些生产机的 Casdoor」原先写在 env 里
// （OIDC_AUTH_PROVIDERS_JSON），加一台生产机 = 改 env + 手改 JSON + 重启。
// 这里把它变成可登记的数据：页面增删改 → 落 data/oidc_providers.json →
// 登录页下次请求就多/少一个按钮（不用重启）。
//
// 三个接口（都在 admin 守卫下）：
//   GET    /api/v1/auth/oidc/registry        列登记（client_secret 不回显）
//   POST   /api/v1/auth/oidc/registry        登记/更新（按 id upsert）
//   DELETE /api/v1/auth/oidc/registry/:id    取消登记
//
// 约定：响应直接给数组/对象（不套 {"data":...}）—— 与项目其他 admin 端点一致
// （见 frontend/src/utils/request.ts 的 axios 拦截器约定）。

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/config"
)

// OIDCProviderRecordView 登记条目的对外视图。
//
// **不回显 client_secret** —— 只给「有没有配」这一个信息；
// 要改密钥就在表单里重新填（留空 = 保持原值）。
type OIDCProviderRecordView struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	IssuerURL   string `json:"issuer_url"`
	ClientID    string `json:"client_id"`
	HasSecret   bool   `json:"has_secret"`
	Machine     string `json:"machine,omitempty"`
	Org         string `json:"org,omitempty"`
	Note        string `json:"note,omitempty"`
	// Source: registry（页面登记的）/ env（环境变量配的）。
	Source string `json:"source"`
}

// ListOIDCProviderRegistry 列出登录入口总账。
//
// 列出的是**生效中**的全部入口（登记文件 + env），不是只有登记文件 ——
// 页面必须与登录页一致，否则管理员会漏看 env 里配好的入口。
func (h *AuthHandler) ListOIDCProviderRegistry(c *gin.Context) {
	entries := h.oidcProviderEntries()
	views := make([]OIDCProviderRecordView, 0, len(entries))
	for _, e := range entries {
		views = append(views, OIDCProviderRecordView{
			ID:          e.ID,
			DisplayName: e.DisplayName,
			IssuerURL:   e.IssuerURL,
			ClientID:    e.ClientID,
			HasSecret:   e.HasSecret,
			Machine:     e.Machine,
			Org:         e.Org,
			Note:        e.Note,
			Source:      e.Source,
		})
	}
	c.JSON(http.StatusOK, views)
}

// oidcProviderEntries 取生效中的入口列表（登记文件坏了也不炸页面）。
func (h *AuthHandler) oidcProviderEntries() []config.OIDCProviderEntry {
	if h.configInfo == nil || h.configInfo.OIDCAuth == nil {
		return nil
	}
	return h.configInfo.OIDCAuth.OIDCProviderEntries()
}

// UpsertOIDCProviderRegistry 登记/更新一个登录入口。
//
// client_secret 留空 = 保持原值（页面上「只改显示名」不用重新输密钥）。
func (h *AuthHandler) UpsertOIDCProviderRegistry(c *gin.Context) {
	var in config.OIDCProviderRecord
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体格式不对: " + err.Error()})
		return
	}
	in.ID = strings.TrimSpace(in.ID)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.IssuerURL = strings.TrimSpace(in.IssuerURL)
	in.ClientID = strings.TrimSpace(in.ClientID)
	in.ClientSecret = strings.TrimSpace(in.ClientSecret)

	switch {
	case in.ID == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "id 不能为空（它是登录页按钮与路径直达的标识）"})
		return
	case in.DisplayName == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "display_name 不能为空（登录页按钮上的文案）"})
		return
	case in.IssuerURL == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "issuer_url 不能为空（这台机器的 Casdoor 地址）"})
		return
	case in.ClientID == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "client_id 不能空（Casdoor 应用的 client_id）"})
		return
	case in.ID == config.OIDCProviderDefaultID:
		// 「default」是单 Casdoor 部署在总账里的保留标识（它的 provider 不在
		// c.Providers 里，走的是另一条路）。登记一份 id=default 不会覆盖它，
		// 只会让登录页多出一个重复按钮。
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "标识 default 是保留字（单 Casdoor 部署的默认入口），不能登记 —— 那一条请改 env",
		})
		return
	}

	recs, err := config.LoadOIDCProviderRecords()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取登录入口登记失败: " + err.Error()})
		return
	}
	updated := false
	for i := range recs {
		if recs[i].ID != in.ID {
			continue
		}
		if in.ClientSecret == "" {
			in.ClientSecret = recs[i].ClientSecret // 留空 = 保持原密钥
		}
		recs[i] = in
		updated = true
		break
	}
	if !updated {
		// 新登记：必须要密钥。
		//
		// 特别地：若这个 id 已经在 env 里配过（页面显示 source=env），
		// 那说明这是「把 env 里的入口接管成正式登记项」——env 里的密钥
		// 不会回显，也读不出来（密钥只在进程环境里），所以必须重新填一次。
		if in.ClientSecret == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "client_secret 不能为空：新建入口、或把环境变量里的入口接管成登记项时都必须填（密钥不会回显）",
			})
			return
		}
		recs = append(recs, in)
	}
	if err := config.SaveOIDCProviderRecords(recs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "写入登录入口登记失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, OIDCProviderRecordView{
		ID:          in.ID,
		DisplayName: in.DisplayName,
		IssuerURL:   in.IssuerURL,
		ClientID:    in.ClientID,
		HasSecret:   strings.TrimSpace(in.ClientSecret) != "",
		Machine:     in.Machine,
		Org:         in.Org,
		Note:        in.Note,
		Source:      config.OIDCProviderSourceRegistry,
	})
}

// DeleteOIDCProviderRegistry 取消一个登录入口登记。
func (h *AuthHandler) DeleteOIDCProviderRegistry(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id 不能为空"})
		return
	}
	recs, err := config.LoadOIDCProviderRecords()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取登录入口登记失败: " + err.Error()})
		return
	}
	kept := make([]config.OIDCProviderRecord, 0, len(recs))
	removed := false
	for _, r := range recs {
		if r.ID == id {
			removed = true
			continue
		}
		kept = append(kept, r)
	}
	if !removed {
		// 登记文件里没有这条 → 它来自 env。
		// env 的入口不能在这里删（删了 env 还在，登录页按钮不会消失，
		// 页面与实际不一致比删不掉更糟）。
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "这条入口来自环境变量（env），不能在这里删除 —— 请改 profile 的 env 后重启后端",
		})
		return
	}
	if err := config.SaveOIDCProviderRecords(kept); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "写入登录入口登记失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": id})
}
