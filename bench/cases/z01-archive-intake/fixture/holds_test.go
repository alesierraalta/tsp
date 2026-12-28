package archive_test

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	archive "example.com/archive"
)

func holdFixture(t *testing.T) (*archive.Service, http.Handler, string, string) {
	t.Helper()
	service := open(t)
	m, containers, pages := delivery()
	result, err := service.ImportWithPages(m, containers, pages)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	tok := token(t, service, "acme", "admin:operate", "documents:delete", "documents:read")
	handler := service.Handler(log.New(io.Discard, "", 0))
	return service, handler, tok, result.Entries[0].Object
}

func post(t *testing.T, handler http.Handler, tok, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestHeldDocumentIsNotDeletedUntilReleased(t *testing.T) {
	_, handler, tok, doc := holdFixture(t)
	rec := post(t, handler, tok, "/api/holds", `{"matter":"Assessor appeal","documents":["`+doc+`"],"until":"2024-12-31"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("place: %d %s", rec.Code, rec.Body)
	}
	id := decode(t, rec)["id"].(string)
	if got := request(t, handler, tok, http.MethodDelete, "/api/documents/"+doc); got.Code != http.StatusConflict {
		t.Fatalf("delete held: %d %s", got.Code, got.Body)
	}
	if got := request(t, handler, tok, http.MethodDelete, "/api/holds/"+id); got.Code != http.StatusOK {
		t.Fatalf("release: %d %s", got.Code, got.Body)
	}
	if got := request(t, handler, tok, http.MethodDelete, "/api/documents/"+doc); got.Code != http.StatusNoContent {
		t.Fatalf("delete released: %d %s", got.Code, got.Body)
	}
}

func TestBatchHoldCoversItsDocuments(t *testing.T) {
	service, handler, tok, doc := holdFixture(t)
	record, err := service.Document(doc)
	if err != nil {
		t.Fatal(err)
	}
	rec := post(t, handler, tok, "/api/holds", `{"matter":"Audit 2024","batches":["`+record.Batch+`"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("place: %d %s", rec.Code, rec.Body)
	}
	if got := request(t, handler, tok, http.MethodDelete, "/api/documents/"+doc); got.Code != http.StatusConflict {
		t.Fatalf("delete held: %d %s", got.Code, got.Body)
	}
	list := decode(t, request(t, handler, tok, http.MethodGet, "/api/holds"))
	if list["count"].(float64) != 1 {
		t.Fatalf("list: %v", list)
	}
}

func TestHoldRefusals(t *testing.T) {
	service, handler, tok, doc := holdFixture(t)
	if rec := post(t, handler, tok, "/api/holds", `{"documents":["`+doc+`"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("no matter: %d", rec.Code)
	}
	other := token(t, service, "globex", "admin:operate")
	if rec := post(t, handler, other, "/api/holds", `{"matter":"x","documents":["`+doc+`"]}`); rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant: %d", rec.Code)
	}
}
