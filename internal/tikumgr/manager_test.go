package tikumgr

import (
	"context"
	"path/filepath"
	"testing"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Tiku/tikutest"
)

type stubSlotsProvider struct {
	settings store.RuntimeSettings
}

func (p *stubSlotsProvider) Snapshot() store.RuntimeSettings {
	return p.settings
}

func (p *stubSlotsProvider) UpdateTikuSlots(_ context.Context, defaultID, captionID, audioID string) (store.RuntimeSettings, error) {
	p.settings.TikuDefaultModelID = defaultID
	p.settings.TikuCaptionModelID = captionID
	p.settings.TikuAudioModelID = audioID
	return p.settings, nil
}

func TestManagerLifecycleExactCacheAndWorkAnswer(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "tiku.db"))
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer st.Close()

	key, err := crypto.LoadOrCreateMasterKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("初始化密钥失败: %v", err)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}

	upstream := tikutest.NewFakeUpstream(t, func(req tikutest.ChatRequest) tikutest.ChatReply {
		return tikutest.ChatReply{
			Content:          "<answer>A</answer>",
			PromptTokens:     80,
			CompletionTokens: 12,
			TotalTokens:      92,
		}
	})

	cfg := config.Defaults().Tiku
	cfg.AllowLoopbackUpstreams = true

	slots := &stubSlotsProvider{
		settings: store.RuntimeSettings{
			TikuConcurrency:  4,
			TikuCacheTTLDays: 15,
		},
	}

	mgr, err := NewManager(ctx, st, cipher, cfg, slots, Options{Client: upstream.NewClient(t)})
	if err != nil {
		t.Fatalf("初始化题库管理器失败: %v", err)
	}

	// 目录发现与 models.dev 能力补全
	discovered, err := mgr.DiscoverModels(ctx, "openai-chat", upstream.BaseURL, "test-secret", "openai", "")
	if err != nil || len(discovered) == 0 {
		t.Fatalf("模型目录发现失败: %+v / %v", discovered, err)
	}

	// 保存模型并热加载
	saved, err := mgr.SaveModel(ctx, SaveModelInput{
		ID:              "demo-gpt",
		DisplayName:     "演示模型",
		Protocol:        "openai-chat",
		Vendor:          "openai",
		BaseURL:         upstream.BaseURL,
		Model:           "gpt-4o",
		APIKey:          "test-secret",
		Vision:          true,
		MaxOutputTokens: 2048,
	})
	if err != nil || !saved.HasAPIKey {
		t.Fatalf("保存模型失败: %+v / %v", saved, err)
	}

	// 第一次查询：走上游
	resp1, err := mgr.ManualQuery(ctx, ManualQueryInput{
		ModelID: "demo-gpt",
		Mode:    "cache_first",
		Type:    "single",
		Title:   "世界卫生组织的简称是？",
		Options: "A. WHO\nB. WTO",
	})
	if err != nil {
		t.Fatalf("首次查询失败: %v", err)
	}
	if resp1.Cache.Hit || resp1.Answer != "A" || upstream.Calls() != 1 {
		t.Fatalf("首次查询预期调用上游一次且返回 A，实际: hit=%v ans=%q calls=%d", resp1.Cache.Hit, resp1.Answer, upstream.Calls())
	}

	// 第二次完全相同题目：命中精确缓存，0 上游调用
	resp2, err := mgr.ManualQuery(ctx, ManualQueryInput{
		ModelID: "demo-gpt",
		Mode:    "cache_first",
		Type:    "single",
		Title:   "世界卫生组织的简称是？",
		Options: "A. WHO\nB. WTO",
	})
	if err != nil {
		t.Fatalf("二次查询失败: %v", err)
	}
	if !resp2.Cache.Hit || resp2.Answer != "A" || upstream.Calls() != 1 {
		t.Fatalf("二次查询预期命中精确缓存，实际: hit=%v ans=%q calls=%d", resp2.Cache.Hit, resp2.Answer, upstream.Calls())
	}

	// 后台自动测验查同一道题同样复用精确缓存
	workRes, err := mgr.AnswerWorkQuestion(ctx, "quiz-idem-1", "demo-gpt", "cache_first", chaoxing.WorkQuestion{
		ID:    "q-1",
		Type:  "single",
		Title: "世界卫生组织的简称是？",
		Options: []chaoxing.WorkOption{
			{Label: "A", Value: "A", Text: "WHO"},
			{Label: "B", Value: "B", Text: "WTO"},
		},
	})
	if err != nil || !workRes.CacheHit || workRes.Answer != "A" || upstream.Calls() != 1 {
		t.Fatalf("自动测验复用精确缓存异常: %+v calls=%d err=%v", workRes, upstream.Calls(), err)
	}

	// 失效缓存后再次查询应重新请求上游
	if resp2.Cache.EntryID == nil {
		t.Fatal("缓存命中响应缺少 EntryID")
	}
	if _, ok, err := mgr.InvalidateCache(ctx, *resp2.Cache.EntryID, "test"); err != nil || !ok {
		t.Fatalf("失效缓存失败: ok=%v err=%v", ok, err)
	}
	resp3, err := mgr.ManualQuery(ctx, ManualQueryInput{
		ModelID: "demo-gpt",
		Mode:    "cache_first",
		Type:    "single",
		Title:   "世界卫生组织的简称是？",
		Options: "A. WHO\nB. WTO",
	})
	if err != nil || resp3.Cache.Hit || upstream.Calls() != 2 {
		t.Fatalf("缓存失效后应重新请求上游，实际: hit=%v calls=%d err=%v", resp3.Cache.Hit, upstream.Calls(), err)
	}

	// 动态调整 TikuConcurrency 与 TikuCacheTTLDays 后 ReloadRegistry 触发热重建引擎
	prevEngine := mgr.currentEngine()
	slots.settings.TikuConcurrency = 12
	slots.settings.TikuCacheTTLDays = 45
	if err := mgr.ReloadRegistry(ctx); err != nil {
		t.Fatalf("热重载题库配置失败: %v", err)
	}
	if mgr.currentEngine() == prevEngine || mgr.engineConc != 12 || mgr.engineTTLDays != 45 {
		t.Fatalf("题库并发与 TTL 热更新未触发引擎重建: conc=%d ttl=%d", mgr.engineConc, mgr.engineTTLDays)
	}
}
