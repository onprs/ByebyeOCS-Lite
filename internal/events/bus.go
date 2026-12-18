// Package events 提供无阻塞内存发布/订阅总线，用于 SSE 实时状态推送。
package events

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
)

// Event 表示一条推送给前端控制台的实时状态事件。
type Event struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}

// Bus 管理所有活跃 SSE 订阅者的线程安全扇出。
type Bus struct {
	mu      sync.RWMutex
	subs    map[uint64]chan Event
	nextSub uint64
	seq     atomic.Int64
}

// NewBus 创建新的事件总线。
func NewBus() *Bus {
	return &Bus{
		subs: make(map[uint64]chan Event),
	}
}

// Subscribe 注册一个订阅通道，返回通道与取消订阅函数。
func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.nextSub++
	id := b.nextSub
	b.subs[id] = ch
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		if existing, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(existing)
		}
		b.mu.Unlock()
	}
	return ch, cancel
}

// Publish 非阻塞地向所有订阅者广播一条事件；慢客户端的满缓冲直接跳过，绝不阻塞主业务。
func (b *Bus) Publish(eventType string, payload any) {
	if b == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	evt := Event{
		ID:        b.seq.Add(1),
		Type:      eventType,
		Payload:   raw,
		Timestamp: time.Now().UTC(),
	}
	b.mu.RLock()
	for _, ch := range b.subs {
		select {
		case ch <- evt:
		default:
		}
	}
	b.mu.RUnlock()
}

// Subscribers 返回当前在线 SSE 连接数。
func (b *Bus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
