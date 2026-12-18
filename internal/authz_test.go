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
