package hermes

import (
	"testing"

	"github.com/heliantheons/common/errs"
)

func TestDetectPolicyCycle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		adj     map[string][]string
		wantErr bool
	}{
		{
			name: "diamond DAG is valid",
			adj: map[string][]string{
				"senior": {"dev", "admin"},
				"dev":    {"base"},
				"admin":  {"base"},
				"base":   nil,
			},
			wantErr: false,
		},
		{
			name: "self cycle rejected",
			adj: map[string][]string{
				"a": {"a"},
			},
			wantErr: true,
		},
		{
			name: "three-node cycle rejected",
			adj: map[string][]string{
				"a": {"b"},
				"b": {"c"},
				"c": {"a"},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := detectPolicyCycle(tt.adj)
			if (err != nil) != tt.wantErr {
				t.Fatalf("detectPolicyCycle() err = %v, wantErr = %v", err, tt.wantErr)
			}
			if tt.wantErr && !errs.IsKind(err, errs.KindInvalid) {
				t.Fatalf("expected KindInvalid, got %v", err)
			}
		})
	}
}

func TestValidatePolicyAndEdgeFields(t *testing.T) {
	t.Parallel()

	if err := validatePolicyFields("hermes", "domain_dev", "域开发者", []string{"*", "app/code", "@base"}); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	if err := validatePolicyFields("hermes", "@bad", "bad", []string{"app/code"}); err == nil {
		t.Fatal("expected policy_id with @ to fail")
	}
	if err := validatePolicyFields("hermes", "ok", "ok", []string{"/leading"}); err == nil {
		t.Fatal("expected leading slash scope to fail")
	}

	if err := validateEdgeFields("hermes", "user:u1", "@domain_dev", "domain:platform"); err != nil {
		t.Fatalf("valid edge rejected: %v", err)
	}
	if err := validateEdgeFields("hermes", "team:dev", "members", "team:dev"); err == nil {
		t.Fatal("expected self-loop edge to fail")
	}
	if err := validateEdgeFields("hermes", "user:", "members", "team:dev"); err == nil {
		t.Fatal("expected empty entity id to fail")
	}
	if isSkeletonEntity("user:u1") {
		t.Fatal("user:u1 must not be skeleton entity")
	}
	if !isSkeletonEntity("team:dev") {
		t.Fatal("team:dev must be skeleton entity")
	}
}

func TestAuthzBrokerBroadcastAndCoalesce(t *testing.T) {
	t.Parallel()

	broker := NewAuthzBroker()
	sub1, cancel1 := broker.Subscribe()
	defer cancel1()
	sub2, cancel2 := broker.Subscribe()

	want := edgeNotice("hermes", authzNoticeOpUpsert, "user:u1")
	broker.Broadcast(want)

	got1 := <-sub1
	got2 := <-sub2
	if got1 != want || got2 != want {
		t.Fatalf("broadcast mismatch: got1=%+v got2=%+v want=%+v", got1, got2, want)
	}

	// 取消订阅后通道关闭，继续广播不会 panic
	cancel2()
	if _, open := <-sub2; open {
		t.Fatal("expected unsubscribed channel to be closed")
	}

	// 慢订阅者缓冲区溢出时，积压消息被合并为一条全量重载通知（ServiceID == "" && Skeleton == true）
	for range brokerSubBufferSize + 10 {
		broker.Broadcast(want)
	}
	sawReload := false
	for len(sub1) > 0 {
		n := <-sub1
		if n.ServiceID == "" && n.Skeleton {
			sawReload = true
		}
	}
	if !sawReload {
		t.Fatal("expected coalesced full-reload notice on buffer overflow")
	}

	parsed, err := parseAuthzNotice(`{"service_id":"hermes","kind":"edge","op":"delete","skeleton":false,"entity":"user:u1"}`)
	if err != nil {
		t.Fatalf("parseAuthzNotice() err = %v", err)
	}
	if parsed.ServiceID != "hermes" || parsed.Skeleton || parsed.Entity != "user:u1" {
		t.Fatalf("parsed notice = %+v", parsed)
	}
}
