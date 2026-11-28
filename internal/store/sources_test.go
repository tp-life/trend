package store

import (
	"encoding/json"
	"testing"
)

func TestMergeProtectedSourceConfigPreservesMaskedCookie(t *testing.T) {
	existing := json.RawMessage(`{"url":"https://www.zhihu.com/hot","cookies":"z_c0=real_token_value"}`)
	incomingKeep := json.RawMessage(`{"url":"https://www.zhihu.com/billboard","cookies":"••••••••","has_cookies":true}`)
	merged := mergeProtectedSourceConfig(existing, incomingKeep)
	var m map[string]any
	if err := json.Unmarshal(merged, &m); err != nil {
		t.Fatal(err)
	}
	if m["cookies"] != "z_c0=real_token_value" {
		t.Fatalf("expected original cookie to be preserved, got %v", m["cookies"])
	}
	if _, exists := m["has_cookies"]; exists {
		t.Fatal("expected helper key has_cookies to be stripped before persistence")
	}

	incomingReplace := json.RawMessage(`{"url":"https://www.zhihu.com/hot","cookies":"z_c0=new_token"}`)
	merged2 := mergeProtectedSourceConfig(existing, incomingReplace)
	_ = json.Unmarshal(merged2, &m)
	if m["cookies"] != "z_c0=new_token" {
		t.Fatalf("expected updated cookie, got %v", m["cookies"])
	}
}
