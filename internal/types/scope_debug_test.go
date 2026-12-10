package types

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 临时排查用：把库里那把 key 的 scope 读出来，看它到底允不允许那个 KB。
//
// 现象：GEO-K 用 X-API-Key 调 WeKnora 的 KB 接口，一律 403
// 「API key scope does not allow one or more knowledge bases」，
// 但库里 tenant_api_keys.knowledge_base_ids 明确列了那个 KB。
//
// 这个测试直接读库、走 GORM（和 AuthenticateAPIKey 同一条路径），
// 然后用 AuthorizeTenantAPIKeyKnowledgeBases 判定。
// 不需要重启 WeKnora 就能定位问题在「读库」还是「判定」。
//
// 手动跑：
//   WEKNORA_SCOPE_DEBUG=1 go test -run TestScopeDebug -v ./internal/types/
func TestScopeDebug(t *testing.T) {
	if os.Getenv("WEKNORA_SCOPE_DEBUG") == "" {
		t.Skip("WEKNORA_SCOPE_DEBUG 未设置")
	}
	dsn := os.Getenv("WEKNORA_DEBUG_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_DEBUG_DSN 未设置")
	}

	// 用 gorm 直连，模型和 AuthenticateAPIKey 一致
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("连库失败: %v", err)
	}

	var key TenantAPIKey
	if err := db.Where("name = ?", "geo-k-integration").First(&key).Error; err != nil {
		t.Fatalf("读 key 失败: %v", err)
	}

	t.Logf("KeyHash 前缀: %.20s…", key.KeyHash)
	t.Logf("ScopeType: %q  FullAccess: %v", key.ScopeType, key.FullAccess)
	t.Logf("KnowledgeBaseIDs (len=%d): %#v", len(key.KnowledgeBaseIDs), key.KnowledgeBaseIDs)
	t.Logf("Capabilities: %#v", key.Capabilities)

	scope := TenantAPIKeyScope{
		KeyID:            key.ID,
		Name:             key.Name,
		ScopeType:        key.ScopeType,
		FullAccess:       key.FullAccess,
		KnowledgeBaseIDs: key.KnowledgeBaseIDs,
		Capabilities:     key.Capabilities,
	}
	t.Logf("IsKnowledgeBaseRestricted: %v", scope.IsKnowledgeBaseRestricted())

	for _, kbID := range []string{
		"186ed7c0-1ad1-4d4b-b45f-7b586b5e6424",
		"cc845344-f54d-4152-afa8-beafec31f38e",
		"39948755-7ed9-4d4f-969b-d4b587ae4e5f",
	} {
		allowed := scope.AllowsKnowledgeBase(kbID)
		t.Logf("AllowsKnowledgeBase(%s) = %v", kbID, allowed)
	}

	ctx := WithTenantAPIKeyScope(context.Background(), scope)
	err = AuthorizeTenantAPIKeyKnowledgeBases(ctx, "186ed7c0-1ad1-4d4b-b45f-7b586b5e6424")
	t.Logf("Authorize(186ed7c0…) = %v", err)
}
