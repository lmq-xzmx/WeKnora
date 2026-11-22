package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// newDocNoteRouteTestEngine builds a router carrying only the annotation
// routes, with a knowledge base lookup that answers for one KB.
func newDocNoteRouteTestEngine(t *testing.T, callerTenantID uint64, kbLookup *stubWikiKBLookup) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	enabled := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enabled},
	}
	guards := &rbacGuards{
		cfg:       cfg,
		kbService: kbLookup,
	}

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, callerTenantID)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), callerTenantID)
		c.Next()
	})

	RegisterDocNoteRoutes(r.Group("/api/v1"), &handler.DocNoteHandler{}, guards)
	return r
}

func docNoteKBFixture() *stubWikiKBLookup {
	return &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-allowed": {ID: "kb-allowed", TenantID: 1, Type: types.KnowledgeBaseTypeWiki},
			"kb-victim":  {ID: "kb-victim", TenantID: 999, Type: types.KnowledgeBaseTypeWiki},
		},
	}
}

// Every annotation route must refuse a knowledge base belonging to another
// workspace. The annotation endpoint reads document content, so a missing
// tenant check here is a cross-tenant read of the whole document.
func TestDocNoteRoutesDenyCrossTenantKB(t *testing.T) {
	engine := newDocNoteRouteTestEngine(t, 1, docNoteKBFixture())

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/knowledge-bases/kb-victim/doc-notes?target_type=knowledge&target_id=d1", ""},
		{http.MethodPost, "/api/v1/knowledge-bases/kb-victim/doc-notes", `{"target_type":"knowledge","target_id":"d1","content":"x"}`},
		{http.MethodPost, "/api/v1/knowledge-bases/kb-victim/doc-notes/n1/replies", `{"content":"x"}`},
		{http.MethodDelete, "/api/v1/knowledge-bases/kb-victim/doc-notes/n1", ""},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			var req *http.Request
			if tc.body == "" {
				req = httptest.NewRequest(tc.method, tc.path, nil)
			} else {
				req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
			}
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

// The four annotation routes must actually be registered under the
// documented paths. A renamed route would leave the frontend calling a
// 404 that only shows up in the browser.
func TestDocNoteRoutesAreRegistered(t *testing.T) {
	engine := newDocNoteRouteTestEngine(t, 1, docNoteKBFixture())

	for _, route := range engine.Routes() {
		t.Logf("%s %s", route.Method, route.Path)
	}

	registered := map[string]bool{}
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = true
	}

	require.True(t, registered[http.MethodGet+" /api/v1/knowledge-bases/:id/doc-notes"])
	require.True(t, registered[http.MethodPost+" /api/v1/knowledge-bases/:id/doc-notes"])
	require.True(t, registered[http.MethodPost+" /api/v1/knowledge-bases/:id/doc-notes/:note_id/replies"])
	require.True(t, registered[http.MethodDelete+" /api/v1/knowledge-bases/:id/doc-notes/:note_id"])
}
