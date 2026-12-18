// Package tikumgr 封装 ByebyeOCS-Tiku 核心引擎、SQLite 持久化存储与热更新模型管理。
package tikumgr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	tiku "github.com/onprs/ByebyeOCS-Tiku"
)

// SlotsProvider 提供当前题库默认主答、图片转述、音频转写槽位及缓存 TTL。
type SlotsProvider interface {
	Snapshot() store.RuntimeSettings
	UpdateTikuSlots(ctx context.Context, defaultID, captionID, audioID string) (store.RuntimeSettings, error)
}

// Manager 统一管理题库上游模型配置、原子热切换、模型发现/探测、在线查题与自动做题。
type Manager struct {
	store         *store.Store
	cipher        *crypto.Cipher
	cfg           config.TikuConfig
	slots         SlotsProvider
	registry      *tiku.Registry
	client        *tiku.Client
	allowLoopback bool

	engineMu      sync.RWMutex
	engine        *tiku.Engine
	engineConc    int
	engineTTLDays int

	reloadMu sync.Mutex
}

// Options 允许在测试时注入自定义 tiku.Client（如 tikutest.FakeUpstream）。
type Options struct {
	Client *tiku.Client
}

// NewManager 初始化题库管理器，从数据库加载已有模型与加密密钥并构建热更新引擎。
func NewManager(ctx context.Context, s *store.Store, cipher *crypto.Cipher, cfg config.TikuConfig, slots SlotsProvider, opts Options) (*Manager, error) {
	client := opts.Client
	if client == nil {
		var err error
		client, err = tiku.NewClient(tiku.ClientOptions{
			AllowLoopback: cfg.AllowLoopbackUpstreams,
			AllowFakeIP:   cfg.AllowFakeIP,
			Timeout:       time.Duration(cfg.TimeoutSeconds) * time.Second,
		})
		if err != nil {
			return nil, fmt.Errorf("初始化题库客户端失败: %w", err)
		}
	}

	registry := tiku.NewRegistry(nil, nil)
	conc := cfg.Concurrency
	if slots != nil {
		if snap := slots.Snapshot(); snap.TikuConcurrency > 0 {
			conc = snap.TikuConcurrency
		}
	}
	m := &Manager{
		store:         s,
		cipher:        cipher,
		cfg:           cfg,
		slots:         slots,
		registry:      registry,
		client:        client,
		allowLoopback: cfg.AllowLoopbackUpstreams,
	}
	engine, err := m.newEngine(conc)
	if err != nil {
		return nil, fmt.Errorf("初始化题库核心引擎失败: %w", err)
	}
	m.engine = engine
	m.engineConc = conc
	m.engineTTLDays = m.effectiveCacheTTLDays()
	if err := m.ReloadRegistry(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) newEngine(concurrency int) (*tiku.Engine, error) {
	if concurrency <= 0 {
		concurrency = m.cfg.Concurrency
	}
	return tiku.NewEngine(tiku.Options{
		Registry: m.registry,
		Client:   m.client,
		Store:    m.store.TikuStore(),
		Limits: tiku.Limits{
			MaxOutputTokens: m.cfg.MaxOutputTokens,
			Concurrency:     concurrency,
			Timeout:         time.Duration(m.cfg.TimeoutSeconds) * time.Second,
		},
		Cache: tiku.CacheOptions{
			TTLDays:       m.effectiveCacheTTLDays(),
			MaxTTLDays:    m.cfg.MaxCacheTTLDays,
			SharedEnabled: true,
		},
	})
}

func (m *Manager) currentEngine() *tiku.Engine {
	m.engineMu.RLock()
	defer m.engineMu.RUnlock()
	return m.engine
}

// ReloadRegistry 从数据库读取全部模型、解密密钥并原子替换运行时注册表；若题库并发变更则同步重建引擎。
func (m *Manager) ReloadRegistry(ctx context.Context) error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	rows, err := m.store.ListModels(ctx)
	if err != nil {
		return err
	}
	items := make([]tiku.Model, 0, len(rows))
	keys := make(map[string]string, len(rows))
	for _, row := range rows {
		items = append(items, row.ToTikuModel())
		if len(row.APIKeyCiphertext) > 0 {
			plain, err := m.cipher.Decrypt(row.APIKeyCiphertext, modelKeyAAD(row.ID))
			if err != nil {
				return fmt.Errorf("解密模型 %s 密钥失败: %w", row.ID, err)
			}
			keys[row.ID] = string(plain)
		}
	}

	defaultID, captionID, audioID := "", "", ""
	targetConc := m.cfg.Concurrency
	if m.slots != nil {
		snap := m.slots.Snapshot()
		defaultID = snap.TikuDefaultModelID
		captionID = snap.TikuCaptionModelID
		audioID = snap.TikuAudioModelID
		if snap.TikuConcurrency > 0 {
			targetConc = snap.TikuConcurrency
		}
	}
	// 如果尚未显式指定默认模型，则自动选取第一个未停用模型作为默认，降低开箱门槛。
	if defaultID == "" {
		for _, item := range items {
			if !item.Disabled {
				defaultID = item.ID
				break
			}
		}
	}
	if err := m.registry.ReplaceWithDefaultSlots(items, keys, defaultID, captionID, audioID); err != nil {
		return err
	}
	targetTTL := m.effectiveCacheTTLDays()
	m.engineMu.RLock()
	needRebuild := m.engine == nil || (targetConc > 0 && targetConc != m.engineConc) || targetTTL != m.engineTTLDays
	m.engineMu.RUnlock()
	if needRebuild {
		nextEngine, err := m.newEngine(targetConc)
		if err != nil {
			return fmt.Errorf("热更新题库引擎失败: %w", err)
		}
		m.engineMu.Lock()
		m.engine = nextEngine
		m.engineConc = targetConc
		m.engineTTLDays = targetTTL
		m.engineMu.Unlock()
	}
	return nil
}

// SaveModelInput 是新增或更新题库上游模型的请求载荷。
type SaveModelInput struct {
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	Protocol        string `json:"protocol"`
	Vendor          string `json:"vendor"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKey          string `json:"api_key"` // 更新时留空则保留原密钥
	Vision          bool   `json:"vision"`
	Audio           bool   `json:"audio"`
	ToolCall        bool   `json:"tool_call"`
	Reasoning       bool   `json:"reasoning"`
	Context         int    `json:"context"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	Disabled        bool   `json:"disabled"`
}

// SaveModel 校验、加密保存并立即热更新模型配置。
func (m *Manager) SaveModel(ctx context.Context, input SaveModelInput) (store.StoredModel, error) {
	id := strings.TrimSpace(input.ID)
	if !tiku.ModelIDPattern.MatchString(id) {
		return store.StoredModel{}, errors.New("模型标识须以小写字母或数字开头，长度 2–64，仅含小写字母、数字、连字符或下划线")
	}
	displayName := strings.TrimSpace(input.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(input.Model)
	}
	if displayName == "" {
		return store.StoredModel{}, errors.New("模型显示名称不能为空")
	}
	modelName := strings.TrimSpace(input.Model)
	if modelName == "" {
		return store.StoredModel{}, errors.New("上游模型标识不能为空")
	}
	protocol := strings.TrimSpace(input.Protocol)
	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")

	existing, err := m.store.GetModel(ctx, id)
	if err != nil {
		return store.StoredModel{}, err
	}
	apiKey := strings.TrimSpace(input.APIKey)
	keepExisting := existing != nil && apiKey == ""
	hasKey := apiKey != "" || (existing != nil && existing.HasAPIKey)

	if err := tiku.ValidateConnection(protocol, baseURL, hasKey, m.allowLoopback); err != nil {
		return store.StoredModel{}, err
	}

	maxOut := input.MaxOutputTokens
	if maxOut <= 0 {
		maxOut = 4096
	}
	if maxOut > m.cfg.MaxOutputTokens {
		maxOut = m.cfg.MaxOutputTokens
	}

	var cipherBytes []byte
	if apiKey != "" {
		cipherBytes, err = m.cipher.Encrypt([]byte(apiKey), modelKeyAAD(id))
		if err != nil {
			return store.StoredModel{}, fmt.Errorf("加密保存模型密钥失败: %w", err)
		}
	}

	record := store.StoredModel{
		ID:               id,
		DisplayName:      displayName,
		Protocol:         protocol,
		Vendor:           strings.TrimSpace(input.Vendor),
		BaseURL:          baseURL,
		ModelName:        modelName,
		APIKeyCiphertext: cipherBytes,
		Vision:           input.Vision,
		Audio:            input.Audio,
		ToolCall:         input.ToolCall,
		Reasoning:        input.Reasoning,
		Context:          input.Context,
		MaxOutputTokens:  maxOut,
		Disabled:         input.Disabled,
	}
	if err := m.store.UpsertModel(ctx, record, keepExisting); err != nil {
		return store.StoredModel{}, err
	}
	if err := m.ReloadRegistry(ctx); err != nil {
		return store.StoredModel{}, err
	}
	saved, err := m.store.GetModel(ctx, id)
	if err != nil || saved == nil {
		return record, err
	}
	return *saved, nil
}

// DeleteModel 删除指定模型并热刷新注册表，同时清理指向它的槽位。
func (m *Manager) DeleteModel(ctx context.Context, id string) error {
	if err := m.store.DeleteModel(ctx, id); err != nil {
		return err
	}
	if m.slots != nil {
		snap := m.slots.Snapshot()
		changed := false
		if snap.TikuDefaultModelID == id {
			snap.TikuDefaultModelID = ""
			changed = true
		}
		if snap.TikuCaptionModelID == id {
			snap.TikuCaptionModelID = ""
			changed = true
		}
		if snap.TikuAudioModelID == id {
			snap.TikuAudioModelID = ""
			changed = true
		}
		if changed {
			_, _ = m.slots.UpdateTikuSlots(ctx, snap.TikuDefaultModelID, snap.TikuCaptionModelID, snap.TikuAudioModelID)
		}
	}
	return m.ReloadRegistry(ctx)
}

// SetModelDisabled 启用或停用指定模型并同步到引擎与注册表。
func (m *Manager) SetModelDisabled(ctx context.Context, id string, disabled bool) error {
	if err := m.currentEngine().SetModelDisabled(ctx, id, disabled); err != nil {
		return err
	}
	return m.ReloadRegistry(ctx)
}

// ListModels 返回模型列表与当前默认/图片/音频槽位信息。
func (m *Manager) ListModels(ctx context.Context) ([]store.StoredModel, map[string]string, error) {
	items, err := m.store.ListModels(ctx)
	if err != nil {
		return nil, nil, err
	}
	slots := map[string]string{
		"default_model_id": m.registry.DefaultID(),
		"caption_model_id": m.registry.CaptionID(),
		"audio_model_id":   m.registry.AudioID(),
	}
	return items, slots, nil
}

// UpdateSlots 更新默认主答、图片转述与音频转写模型槽位并即时生效。
func (m *Manager) UpdateSlots(ctx context.Context, defaultID, captionID, audioID string) error {
	if m.slots != nil {
		if _, err := m.slots.UpdateTikuSlots(ctx, strings.TrimSpace(defaultID), strings.TrimSpace(captionID), strings.TrimSpace(audioID)); err != nil {
			return err
		}
	}
	return m.ReloadRegistry(ctx)
}

// DiscoverModels 读取上游可用模型目录，并利用内置 models.dev 元数据自动补全能力标记。
func (m *Manager) DiscoverModels(ctx context.Context, protocol, baseURL, apiKey, vendor, existingModelID string) ([]tiku.DiscoveredModel, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" && strings.TrimSpace(existingModelID) != "" {
		key = m.registry.Key(strings.TrimSpace(existingModelID))
	}
	if err := tiku.ValidateConnection(strings.TrimSpace(protocol), strings.TrimRight(strings.TrimSpace(baseURL), "/"), key != "", m.allowLoopback); err != nil {
		return nil, err
	}
	discovered, err := m.currentEngine().DiscoverModels(ctx, strings.TrimSpace(protocol), strings.TrimRight(strings.TrimSpace(baseURL), "/"), key)
	if err != nil {
		return nil, err
	}
	return tiku.EnrichDiscoveredModels(discovered, strings.TrimSpace(vendor)), nil
}

// CheckReachability 执行无 token 消耗的上游连通性检查。
func (m *Manager) CheckReachability(ctx context.Context, protocol, baseURL, apiKey, existingModelID string) error {
	key := strings.TrimSpace(apiKey)
	if key == "" && strings.TrimSpace(existingModelID) != "" {
		key = m.registry.Key(strings.TrimSpace(existingModelID))
	}
	if err := tiku.ValidateConnection(strings.TrimSpace(protocol), strings.TrimRight(strings.TrimSpace(baseURL), "/"), key != "", m.allowLoopback); err != nil {
		return err
	}
	return m.currentEngine().CheckReachability(ctx, strings.TrimSpace(protocol), strings.TrimRight(strings.TrimSpace(baseURL), "/"), key)
}

// TestModel 对已保存的模型执行连通性（connectivity）或功能性（functional）实测。
func (m *Manager) TestModel(ctx context.Context, modelID, kind string, confirmCost bool) (tiku.TestResult, error) {
	if strings.TrimSpace(kind) == "" {
		kind = "connectivity"
	}
	return m.currentEngine().TestModel(ctx, strings.TrimSpace(modelID), strings.TrimSpace(kind), confirmCost)
}

// ManualQueryInput 是控制台独立在线查题的请求入参。
type ManualQueryInput struct {
	ModelID string   `json:"model_id"`
	Mode    string   `json:"mode"` // cache_first / always_llm
	Title   string   `json:"title"`
	Options string   `json:"options"`
	Type    string   `json:"type"`
	Images  []string `json:"images,omitempty"`
	Audios  []string `json:"audios,omitempty"`
}

// ManualQuery 执行一次手动查题，复用相同精确缓存与用量事实记录。
func (m *Manager) ManualQuery(ctx context.Context, input ManualQueryInput) (*tiku.Response, error) {
	modelID := strings.TrimSpace(input.ModelID)
	if modelID == "" {
		modelID = m.registry.DefaultID()
	}
	if modelID == "" {
		return nil, tiku.NewError("model_not_configured", "尚未配置可用题库模型，请先在题库页面添加模型", 400, false)
	}
	mode := strings.TrimSpace(input.Mode)
	if mode == "" {
		mode = "cache_first"
	}
	ttlDays := m.effectiveCacheTTLDays()
	reqID := tiku.NewUUID()
	return m.currentEngine().Answer(ctx, tiku.Request{
		RequestID:       reqID,
		ModelOfferingID: modelID,
		Mode:            mode,
		CacheScope:      "shared",
		CacheScopeKey:   "personal-shared",
		Question: tiku.QuestionInput{
			Title:   input.Title,
			Options: input.Options,
			Type:    input.Type,
			Images:  input.Images,
			Audios:  input.Audios,
		},
		Budget: tiku.Budget{
			MaxOutputTokens: m.effectiveOutputBudget(modelID),
		},
		CachePolicy: &tiku.CachePolicy{
			Allow:   true,
			TTLDays: ttlDays,
		},
	}, "manual/"+reqID)
}

// WorkAnswerResult 返回单题查询标识、答案与缓存命中标记。
type WorkAnswerResult struct {
	QueryID  string
	Answer   string
	CacheHit bool
}

// AnswerWorkQuestion 为后台全自动章节测验执行单题作答，带幂等键、图片/音频转码与精确缓存。
func (m *Manager) AnswerWorkQuestion(ctx context.Context, idempotencyKey, modelID, mode string, question chaoxing.WorkQuestion) (WorkAnswerResult, error) {
	targetModel := strings.TrimSpace(modelID)
	if targetModel == "" {
		targetModel = m.registry.DefaultID()
	}
	if targetModel == "" {
		return WorkAnswerResult{}, chaoxing.Fail(chaoxing.FailureCapabilityMissing, "未指定或未配置可用的题库模型")
	}
	if mode != "cache_first" && mode != "always_llm" {
		mode = "cache_first"
	}

	options := make([]string, 0, len(question.Options))
	for _, opt := range question.Options {
		options = append(options, opt.Label+". "+opt.Text)
	}
	images := make([]string, 0, len(question.Images))
	for _, img := range question.Images {
		images = append(images, "data:"+img.MIMEType+";base64,"+img.Base64)
	}
	audios := make([]string, 0, len(question.Audios))
	for _, aud := range question.Audios {
		audios = append(audios, "data:"+aud.MIMEType+";base64,"+aud.Base64)
	}

	req := tiku.Request{
		RequestID:       tiku.NewUUID(),
		ModelOfferingID: targetModel,
		Mode:            mode,
		CacheScope:      "shared",
		CacheScopeKey:   "personal-shared",
		Question: tiku.QuestionInput{
			Title:   question.Title,
			Options: strings.Join(options, "\n"),
			Type:    question.Type,
			Images:  images,
			Audios:  audios,
		},
		Budget: tiku.Budget{
			MaxOutputTokens: m.effectiveOutputBudget(targetModel),
		},
		CachePolicy: &tiku.CachePolicy{
			Allow:   true,
			TTLDays: m.effectiveCacheTTLDays(),
		},
	}

	resp, err := m.currentEngine().Answer(ctx, req, idempotencyKey)
	if err != nil {
		tikuErr := tiku.AsError(err)
		switch tikuErr.Code {
		case "request_in_progress", "rate_limited", "upstream_rate_limited":
			delay := 5 * time.Second
			if tikuErr.Code == "request_in_progress" {
				delay = 90 * time.Second
			}
			return WorkAnswerResult{}, &chaoxing.Failure{
				Code:       tikuErr.Code,
				Class:      chaoxing.FailureRateLimited,
				RetryAfter: delay,
				Detail:     "题库请求达到限流或正在处理中，稍后自动重试",
			}
		case "request_unknown", "upstream_timeout":
			return WorkAnswerResult{}, &chaoxing.Failure{
				Code:   "answer_result_unknown",
				Class:  chaoxing.FailureAnswerUnavailable,
				Detail: "题库模型请求超时或结果尚未明确",
			}
		case "service_unavailable", "upstream_unavailable":
			return WorkAnswerResult{}, &chaoxing.Failure{
				Code:   tikuErr.Code,
				Class:  chaoxing.FailureTransient,
				Detail: tikuErr.Message,
			}
		default:
			return WorkAnswerResult{}, &chaoxing.Failure{
				Code:   tikuErr.Code,
				Class:  chaoxing.FailureAnswerUnavailable,
				Detail: tikuErr.Message,
			}
		}
	}

	if strings.TrimSpace(resp.Answer) == "" {
		return WorkAnswerResult{}, &chaoxing.Failure{
			Code:   "answer_empty",
			Class:  chaoxing.FailureAnswerUnavailable,
			Detail: "题库返回空答案",
		}
	}
	return WorkAnswerResult{
		QueryID:  resp.RequestID,
		Answer:   resp.Answer,
		CacheHit: resp.Cache.Hit,
	}, nil
}

// InvalidateCache 失效单条精确答案缓存（同步联动失效对应音频转写缓存）。
func (m *Manager) InvalidateCache(ctx context.Context, entryID, reason string) (string, bool, error) {
	if strings.TrimSpace(reason) == "" {
		reason = "manual_invalidation"
	}
	return m.currentEngine().InvalidateCache(ctx, strings.TrimSpace(entryID), "", strings.TrimSpace(reason), "admin")
}

func (m *Manager) effectiveOutputBudget(modelID string) int {
	capTokens := m.cfg.MaxOutputTokens
	if capTokens <= 0 {
		capTokens = 16384
	}
	if model := m.registry.Model(modelID); model != nil {
		return model.EffectiveMaxOutputTokens(capTokens)
	}
	return capTokens
}

func (m *Manager) effectiveCacheTTLDays() int {
	if m.slots != nil {
		if d := m.slots.Snapshot().TikuCacheTTLDays; d > 0 {
			return d
		}
	}
	if m.cfg.CacheTTLDays > 0 {
		return m.cfg.CacheTTLDays
	}
	return 30
}

func modelKeyAAD(id string) string {
	return "tiku-model-key:" + id
}
