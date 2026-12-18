// Package runner 提供高并发多账号学习调度、动态节奏控制与全自动章节测验执行能力。
package runner

import (
	"context"
	"errors"
	"sync"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

// RuntimeController 管理可在运行中热调整并持久化的并发与请求节奏参数。
// 同时实现 chaoxing.RuntimePacing 接口，所有适配器共享实时节奏。
type RuntimeController struct {
	store *store.Store

	mu       sync.RWMutex
	settings store.RuntimeSettings
	onChange func(store.RuntimeSettings)
}

var _ chaoxing.RuntimePacing = (*RuntimeController)(nil)

// NewRuntimeController 从静态配置与数据库持久化记录初始化动态运行参数。
func NewRuntimeController(ctx context.Context, s *store.Store, cfg config.Config) (*RuntimeController, error) {
	defaults := store.RuntimeSettings{
		GlobalConcurrency:      cfg.Learning.GlobalConcurrency,
		PerAccountConcurrency:  cfg.Learning.PerAccountConcurrency,
		ChapterConcurrency:     cfg.Learning.ChapterConcurrency,
		RequestIntervalMS:      cfg.Learning.RequestIntervalMS,
		RequestIntervalFloorMS: cfg.Learning.RequestIntervalFloorMS,
		TikuConcurrency:        cfg.Tiku.Concurrency,
		TikuCacheTTLDays:       cfg.Tiku.CacheTTLDays,
	}
	loaded, err := s.LoadRuntimeSettings(ctx, defaults)
	if err != nil {
		return nil, err
	}
	normalizeRuntimeSettings(&loaded, defaults)
	return &RuntimeController{
		store:    s,
		settings: loaded,
	}, nil
}

// SetOnChange 注册参数变更后的联动回调（例如唤醒调度器、更新题库默认槽位）。
func (c *RuntimeController) SetOnChange(fn func(store.RuntimeSettings)) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

// Snapshot 返回当前生效的运行参数副本。
func (c *RuntimeController) Snapshot() store.RuntimeSettings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings
}

// Update 校验、持久化并热应用新的运行参数。
func (c *RuntimeController) Update(ctx context.Context, next store.RuntimeSettings) (store.RuntimeSettings, error) {
	if err := validateRuntimeSettings(next); err != nil {
		return store.RuntimeSettings{}, err
	}
	if err := c.store.SaveRuntimeSettings(ctx, next); err != nil {
		return store.RuntimeSettings{}, err
	}
	c.mu.Lock()
	c.settings = next
	cb := c.onChange
	c.mu.Unlock()
	if cb != nil {
		cb(next)
	}
	return next, nil
}

// UpdateTikuSlots 仅更新题库默认主答/图片转述/音频转写槽位并持久化。
func (c *RuntimeController) UpdateTikuSlots(ctx context.Context, defaultID, captionID, audioID string) (store.RuntimeSettings, error) {
	c.mu.RLock()
	next := c.settings
	c.mu.RUnlock()
	next.TikuDefaultModelID = defaultID
	next.TikuCaptionModelID = captionID
	next.TikuAudioModelID = audioID
	return c.Update(ctx, next)
}

func (c *RuntimeController) GlobalConcurrency() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings.GlobalConcurrency
}

func (c *RuntimeController) PerAccountConcurrency() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings.PerAccountConcurrency
}

func (c *RuntimeController) ChapterConcurrency() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings.ChapterConcurrency
}

func (c *RuntimeController) RequestInterval() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return time.Duration(c.settings.RequestIntervalMS) * time.Millisecond
}

func (c *RuntimeController) RequestIntervalFloor() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return time.Duration(c.settings.RequestIntervalFloorMS) * time.Millisecond
}

func (c *RuntimeController) TikuConcurrency() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings.TikuConcurrency
}

func normalizeRuntimeSettings(s *store.RuntimeSettings, defaults store.RuntimeSettings) {
	if s.GlobalConcurrency < 1 || s.GlobalConcurrency > 256 {
		s.GlobalConcurrency = defaults.GlobalConcurrency
	}
	if s.PerAccountConcurrency < 1 || s.PerAccountConcurrency > 64 {
		s.PerAccountConcurrency = defaults.PerAccountConcurrency
	}
	if s.ChapterConcurrency < 1 || s.ChapterConcurrency > 64 {
		s.ChapterConcurrency = defaults.ChapterConcurrency
	}
	if s.RequestIntervalMS < 50 || s.RequestIntervalMS > 10000 {
		s.RequestIntervalMS = defaults.RequestIntervalMS
	}
	if s.RequestIntervalFloorMS < 50 || s.RequestIntervalFloorMS > s.RequestIntervalMS {
		s.RequestIntervalFloorMS = min(defaults.RequestIntervalFloorMS, s.RequestIntervalMS)
	}
	if s.TikuConcurrency < 1 || s.TikuConcurrency > 32 {
		s.TikuConcurrency = defaults.TikuConcurrency
	}
	if s.TikuCacheTTLDays < 1 || s.TikuCacheTTLDays > 3650 {
		s.TikuCacheTTLDays = defaults.TikuCacheTTLDays
	}
}

func validateRuntimeSettings(s store.RuntimeSettings) error {
	if s.GlobalConcurrency < 1 || s.GlobalConcurrency > 256 {
		return errors.New("全局执行并发必须在 1 至 256 之间")
	}
	if s.PerAccountConcurrency < 1 || s.PerAccountConcurrency > 64 {
		return errors.New("单账号执行并发必须在 1 至 64 之间")
	}
	if s.ChapterConcurrency < 1 || s.ChapterConcurrency > 64 {
		return errors.New("课程同步章节并发必须在 1 至 64 之间")
	}
	if s.RequestIntervalMS < 50 || s.RequestIntervalMS > 10000 {
		return errors.New("上游请求基准间隔必须在 50 至 10000 毫秒之间")
	}
	if s.RequestIntervalFloorMS < 50 || s.RequestIntervalFloorMS > s.RequestIntervalMS {
		return errors.New("上游请求下限间隔必须在 50 至基准间隔之间")
	}
	if s.TikuConcurrency < 1 || s.TikuConcurrency > 32 {
		return errors.New("题库查询并发必须在 1 至 32 之间")
	}
	if s.TikuCacheTTLDays < 1 || s.TikuCacheTTLDays > 3650 {
		return errors.New("题库精确缓存有效期必须在 1 至 3650 天之间")
	}
	return nil
}
