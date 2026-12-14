package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIloMediaHandler_ConfinesToIsoImgAndBlocksSymlinkEscape(t *testing.T) {
	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "downloads")
	outsideDir := filepath.Join(tmp, "outside")
	_ = os.MkdirAll(mediaDir, 0o755)
	_ = os.MkdirAll(outsideDir, 0o755)

	if err := os.WriteFile(filepath.Join(mediaDir, "ubuntu 24.04.iso"), []byte("ISO-DATA"), 0o644); err != nil {
		t.Fatalf("write iso: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "id_rsa"), []byte("PRIVATE-SSH-KEY"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	outsideIso := filepath.Join(outsideDir, "secret.iso")
	if err := os.WriteFile(outsideIso, []byte("OUTSIDE-ISO"), 0o600); err != nil {
		t.Fatalf("write outside iso: %v", err)
	}
	if err := os.Symlink(outsideIso, filepath.Join(mediaDir, "escape.iso")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	h := newIloMediaHandler(mediaDir, "192.168.1.10", 8080)

	// 1. Index encodes spaces in URLs and hides broken/escaping symlinks & non-ISO files
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", idxRec.Code)
	}
	body := idxRec.Body.String()
	if !strings.Contains(body, "http://192.168.1.10:8080/ubuntu%2024.04.iso") {
		t.Fatalf("expected percent-encoded ISO URL in index, got:\n%s", body)
	}
	if strings.Contains(body, "id_rsa") || strings.Contains(body, "escape.iso") {
		t.Fatalf("index leaked non-ISO or escaping symlink: %s", body)
	}

	// 2. Non-ISO file in mediaDir must be rejected with 403
	secReq := httptest.NewRequest(http.MethodGet, "/id_rsa", nil)
	secRec := httptest.NewRecorder()
	h.ServeHTTP(secRec, secReq)
	if secRec.Code != http.StatusForbidden || strings.Contains(secRec.Body.String(), "PRIVATE-SSH-KEY") {
		t.Fatalf("non-ISO file leaked: status=%d body=%q", secRec.Code, secRec.Body.String())
	}

	// 3. Escaping .iso symlink must be blocked by os.OpenRoot
	escReq := httptest.NewRequest(http.MethodGet, "/escape.iso", nil)
	escRec := httptest.NewRecorder()
	h.ServeHTTP(escRec, escReq)
	if escRec.Code == http.StatusOK || strings.Contains(escRec.Body.String(), "OUTSIDE-ISO") {
		t.Fatalf("symlink escape leaked outside file: status=%d", escRec.Code)
	}

	// 4. Legitimate .iso download succeeds
	isoReq := httptest.NewRequest(http.MethodGet, "/ubuntu%2024.04.iso", nil)
	isoRec := httptest.NewRecorder()
	h.ServeHTTP(isoRec, isoReq)
	if isoRec.Code != http.StatusOK || isoRec.Body.String() != "ISO-DATA" {
		t.Fatalf("legitimate ISO download failed: status=%d body=%q", isoRec.Code, isoRec.Body.String())
	}
}
