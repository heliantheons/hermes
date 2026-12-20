package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"

	"github.com/heliantheons/common/logger"
)

// AuthzNotifyChannel PostgreSQL LISTEN/NOTIFY 通道名。
const AuthzNotifyChannel = "authz_changed"

const (
	authzNoticeKindPolicy  = "policy"
	authzNoticeKindEdge    = "edge"
	authzNoticeKindService = "service"

	authzNoticeOpUpsert = "upsert"
	authzNoticeOpDelete = "delete"

	brokerSubBufferSize = 256
	listenMinBackoff    = 500 * time.Millisecond
	listenMaxBackoff    = 10 * time.Second
)

// AuthzNotice 通过 PostgreSQL 事务内 pg_notify 广播的轻量权限变更通知（不落库、无 seq）。
// ServiceID 为空表示订阅方应对所有已加载服务执行全量重载（如 LISTEN 断线重连兜底）。
type AuthzNotice struct {
	ServiceID string `json:"service_id"`
	Kind      string `json:"kind,omitempty"`
	Op        string `json:"op,omitempty"`
	Skeleton  bool   `json:"skeleton"`
	Entity    string `json:"entity,omitempty"`
}

// AuthzBroker 负责监听 PostgreSQL NOTIFY 并向所有下游订阅者（如 gRPC Watch 流）扇出通知。
type AuthzBroker struct {
	mu     sync.RWMutex
	subs   map[uint64]chan AuthzNotice
	nextID uint64
}

// NewAuthzBroker 创建权限变更通知分发器。
func NewAuthzBroker() *AuthzBroker {
	return &AuthzBroker{
		subs: make(map[uint64]chan AuthzNotice),
	}
}

// Subscribe 注册一个通知订阅通道，返回只读通道与取消函数。
func (b *AuthzBroker) Subscribe() (<-chan AuthzNotice, func()) {
	ch := make(chan AuthzNotice, brokerSubBufferSize)
	b.mu.Lock()
	id := b.nextID
	b.nextID++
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

// Broadcast 向所有订阅者非阻塞扇出一条变更通知。
// 若某个订阅者缓冲区已满，会丢弃旧消息并推入一条全量重载兜底通知，避免阻塞监听循环。
func (b *AuthzBroker) Broadcast(notice AuthzNotice) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	for _, ch := range b.subs {
		deliverOrCoalesce(ch, notice)
	}
}

// RunPGListener 建立独立 PostgreSQL 连接执行 LISTEN authz_changed 并持续向订阅者扇出通知。
// 发生断线时自动指数退避重连，重连成功后广播一条全量重载通知兜底，直至 ctx 取消。
func (b *AuthzBroker) RunPGListener(ctx context.Context, dsn string) {
	backoff := listenMinBackoff
	reconnected := false

	for ctx.Err() == nil {
		connected, err := b.listenOnce(ctx, dsn, reconnected)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = listenMinBackoff
			reconnected = true
		}
		logger.Warnf("[Authz] PG LISTEN 断开，%s 后重连: %v", backoff, err)
		if !sleepWithContext(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, listenMaxBackoff)
	}
}

func (b *AuthzBroker) listenOnce(ctx context.Context, dsn string, notifyReload bool) (bool, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return false, fmt.Errorf("connect postgres: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if closeErr := conn.Close(closeCtx); closeErr != nil {
			logger.Debugf("[Authz] close PG LISTEN conn: %v", closeErr)
		}
	}()

	if _, err := conn.Exec(ctx, "LISTEN "+AuthzNotifyChannel); err != nil {
		return false, fmt.Errorf("listen %s: %w", AuthzNotifyChannel, err)
	}
	if notifyReload {
		b.Broadcast(AuthzNotice{Skeleton: true})
	}

	for {
		raw, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		notice, parseErr := parseAuthzNotice(raw.Payload)
		if parseErr != nil {
			logger.Warnf("[Authz] 忽略无法解析的 PG NOTIFY 载荷 %q: %v", raw.Payload, parseErr)
			continue
		}
		b.Broadcast(notice)
	}
}

func deliverOrCoalesce(ch chan AuthzNotice, notice AuthzNotice) {
	select {
	case ch <- notice:
		return
	default:
	}
	// 缓冲区满：排空旧积压并置入全量重载兜底通知
	for {
		select {
		case <-ch:
		default:
			select {
			case ch <- AuthzNotice{Skeleton: true}:
			default:
			}
			return
		}
	}
}

func parseAuthzNotice(payload string) (AuthzNotice, error) {
	var n AuthzNotice
	if err := json.Unmarshal([]byte(payload), &n); err != nil {
		return AuthzNotice{}, err
	}
	return n, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// notifyAuthzChanged 在当前数据库事务内发送 PostgreSQL NOTIFY（事务提交才投递，回滚自动丢弃）。
func notifyAuthzChanged(tx *gorm.DB, notice AuthzNotice) error {
	if tx == nil || tx.Dialector == nil || tx.Dialector.Name() != "postgres" {
		return nil
	}
	payload, err := json.Marshal(notice)
	if err != nil {
		return fmt.Errorf("序列化权限变更通知失败: %w", err)
	}
	if err := tx.Exec("SELECT pg_notify(?, ?)", AuthzNotifyChannel, string(payload)).Error; err != nil {
		return fmt.Errorf("发送权限变更 PG NOTIFY 失败: %w", err)
	}
	return nil
}
