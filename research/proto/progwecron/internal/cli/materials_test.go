package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMaterialsSinglePage(t *testing.T) {
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	const payload = `{
		"total_count": 2, "item_count": 2, "item": [
			{"media_id": "m1", "name": "a.png", "update_time": 1700000000, "url": "https://x/a.png"},
			{"media_id": "m2", "name": "b.png", "update_time": 1700000001, "url": "https://x/b.png"}
		]}`
	d := &stubDoer{status: 200, payload: payload}
	out := &bytes.Buffer{}
	c := &CLI{Client: newTestClient(d, now), Stdout: out}

	if err := c.Materials(context.Background()); err != nil {
		t.Fatalf("Materials: %v", err)
	}
	if len(d.calls) != 1 {
		t.Fatalf("http calls = %d, want 1 (single page)", len(d.calls))
	}
	if !strings.Contains(d.calls[0].URL.Path, "/cgi-bin/material/batchget") {
		t.Errorf("path = %s, want material/batchget", d.calls[0].URL.Path)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(d.bodies[0], &body); err != nil {
		t.Fatalf("bad body: %v", err)
	}
	if body["type"] != "image" || body["offset"] != float64(0) || body["count"] != float64(20) {
		t.Errorf("batchget body = %v, want type=image offset=0 count=20", body)
	}

	got := out.String()
	if !strings.Contains(got, `"total_count": 2`) || !strings.Contains(got, `"item_count": 2`) {
		t.Errorf("stdout missing totals: %s", got)
	}
	for _, id := range []string{"m1", "m2"} {
		if !strings.Contains(got, id) {
			t.Errorf("stdout missing media_id %q: %s", id, got)
		}
	}
}

func TestMaterialsNilClient(t *testing.T) {
	c := &CLI{}
	if err := c.Materials(context.Background()); err == nil {
		t.Fatal("Materials with nil Client should error")
	}
}
