package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestWalletDesktop(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/wallet/desktop" {
			http.NotFound(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer hwt_test_wallet" {
			t.Error("wrong wallet request")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["action"] != "status" || body["orderId"] != "ord_demo" {
			t.Error("wallet query changed")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true,"status":"paid"}`))
	}))
	defer mock.Close()
	srv, _ := setupTestServer(t, mock.URL)
	t.Setenv("HANDRAW_SECRETS", "memory")
	_ = secrets.Set(secrets.SiteToken, "hwt_test_wallet")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	rr := doReq(t, srv.Handler(), srv.Token, "POST", "/api/account/wallet", map[string]any{"action": "status", "orderId": "ord_demo"})
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
}
