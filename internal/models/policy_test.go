package models

import (
	"slices"
	"testing"
)

func TestStringArrayRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   StringArray
	}{
		{name: "empty", in: StringArray{}},
		{name: "simple scopes and policy refs", in: StringArray{"*", "domain/application/create", "app/code", "@domain_admin"}},
		{name: "special chars", in: StringArray{`a,b`, `quote"me`, `back\slash`, "with space", "NULL"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			val, err := tt.in.Value()
			if err != nil {
				t.Fatalf("Value() err = %v", err)
			}
			var got StringArray
			if err := got.Scan(val); err != nil {
				t.Fatalf("Scan(%v) err = %v", val, err)
			}
			if !slices.Equal(got, tt.in) {
				t.Fatalf("roundtrip = %#v, want %#v", got, tt.in)
			}
		})
	}
}
