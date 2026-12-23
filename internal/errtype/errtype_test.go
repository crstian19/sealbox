package errtype

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestOf(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, "<nil>"},
		{"plain", errors.New("sb:{id}"), "*errors.errorString"},
		{"wrapped twice", fmt.Errorf("read sb:{id}: %w", fmt.Errorf("dial: %w", context.DeadlineExceeded)), "context.deadlineExceededError"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Of(tt.err); got != tt.want {
				t.Fatalf("Of() = %q, want %q", got, tt.want)
			}
		})
	}
}
