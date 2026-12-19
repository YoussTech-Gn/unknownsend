package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendTextPostsTheCloudAPIShapeToTheConfiguredBase(t *testing.T) {
	var gotPath, gotAuth, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messages": []map[string]string{{"id": "wamid.fake"}},
		})
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "secret-token", "phone-1", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	id, err := client.SendText(context.Background(), "15551212", "Request received. Awaiting confirmation.")
	if err != nil {
		t.Fatal(err)
	}
	if id != "wamid.fake" {
		t.Fatalf("id %s", id)
	}
	if gotPath != "/phone-1/messages" {
		t.Fatalf("path %s", gotPath)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("authorization header %s", gotAuth)
	}
	if !strings.Contains(gotBody, `"messaging_product":"whatsapp"`) {
		t.Fatalf("body %s", gotBody)
	}
	if strings.Contains(gotBody, "biz_opaque_callback_data") {
		t.Fatal("provider client must not send the message-tracking field")
	}
}
