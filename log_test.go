package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestModuleLogs(t *testing.T) {
	var buf bytes.Buffer
	previous := logs
	logs = newLogger(&buf)
	t.Cleanup(func() { logs = previous })

	scrapeLog.info("progress", "正在比對\n詳情", "run", "42", "remaining", 2)
	notifyLog.warn("delivery_failed", "發送失敗", "run", "42", "listing", 7, "error", errors.New("timeout\nretry"))
	configLog.failure("invalid", "設定檢查失敗", "token", "secret-value")
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	want := []string{
		"level=INFO module=scrape event=progress msg=\"正在比對 · 詳情\" run=42 remaining=2",
		"level=WARN module=notify event=delivery_failed msg=發送失敗 run=42 listing=7",
		"level=ERROR module=config event=invalid msg=設定檢查失敗",
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines", len(lines))
	}
	for i, line := range lines {
		if !strings.HasPrefix(line, "time=") || !strings.Contains(line, want[i]) || strings.Count(line, " msg=") != 1 || strings.Contains(line, "secret-value") {
			t.Errorf("invalid record %d", i)
		}
	}
}
