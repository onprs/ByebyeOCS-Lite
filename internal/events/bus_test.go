package events

import (
	"testing"
	"time"
)

func TestBusPublishSubscribeAndSlowConsumerNonBlocking(t *testing.T) {
	bus := NewBus()
	ch1, cancel1 := bus.Subscribe()
	_, cancel2 := bus.Subscribe()
	defer cancel2()

	if got := bus.Subscribers(); got != 2 {
		t.Fatalf("预期订阅者数 2，实际: %d", got)
	}

	// ch2 故意不消费以填满 64 条缓冲，验证 Publish 绝不阻塞且 ch1 仍能收到前几条消息
	for i := 0; i < 80; i++ {
		bus.Publish("task.progress", map[string]int{"seq": i})
	}

	received := 0
	for {
		select {
		case <-ch1:
			received++
		case <-time.After(50 * time.Millisecond):
			goto done
		}
	}
done:
	if received != 64 {
		t.Fatalf("缓冲区容量应接收 64 条消息，实际: %d", received)
	}

	cancel1()
	if got := bus.Subscribers(); got != 1 {
		t.Fatalf("取消订阅后预期剩余 1，实际: %d", got)
	}
}
