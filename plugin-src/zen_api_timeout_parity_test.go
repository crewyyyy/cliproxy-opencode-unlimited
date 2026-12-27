package main

import (
	"testing"
	"time"
)

func TestOpenCodeDeepSeekTimeoutParity(t *testing.T) {
	if got := openCodeRequestTimeout("deepseek-v4.1-flash-free", false); got != 10*time.Minute {
		t.Fatalf("non-stream DeepSeek timeout = %s, want 10m", got)
	}
	if got := openCodeRequestTimeout("deepseek-v4.1-flash-free", true); got != 15*time.Minute {
		t.Fatalf("stream DeepSeek timeout = %s, want 15m", got)
	}
}

func TestOpenCodeDefaultTimeoutParity(t *testing.T) {
	if got := openCodeRequestTimeout("other-model", false); got != 5*time.Minute {
		t.Fatalf("default non-stream timeout = %s, want 5m", got)
	}
	if got := openCodeRequestTimeout("other-model", true); got != 15*time.Minute {
		t.Fatalf("default stream timeout = %s, want 15m", got)
	}
}
