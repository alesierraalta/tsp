package shiptrack_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/shiptrack"
	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/config"
	"example.com/shiptrack/internal/identity"
)

// fixedNow is the instant the happy-path suite works around: shipments are created in May, the month is
// closed in June, and the events sit inside the ingest window.
var fixedNow = time.Date(2024, 5, 20, 10, 0, 0, 0, time.UTC)

// deployment is a service, its HTTP handler and the token the partners' console uses.
type deployment struct {
	service *shiptrack.Service
	server  *httptest.Server
	token   string
	now     time.Time
}

// openDeployment opens a service on a temporary root with one tenant, one partner, one carrier and the
// default rate book. Every test below starts from it, so the suite runs the code a deployment runs. A
// tune, when given, writes the environment a test means to differ from the defaults.
func openDeployment(t *testing.T, endpoint string, tune ...func(config.Env)) *deployment {
	t.Helper()
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, "UTC")
	env.Set(config.KeyTaxRate, "1900")
	env.Set(config.KeyMaxNote, "256")
	if endpoint != "" {
		env.Set(config.KeyEgress, "127.0.0.1")
		env.Set(config.KeyInsecure, "true")
	}
	for _, write := range tune {
		write(env)
	}
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	now := fixedNow
	service.SetClock(func() time.Time { return now })
	if _, err := service.RegisterPartner(identity.Partner{
		Tenant:   "acme",
		ID:       "shop",
		Name:     "Shop & Co <b>",
		Endpoint: endpoint,
	}); err != nil {
		t.Fatalf("register partner: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID:   "fastco",
		Name: "Fast Co",
		Lanes: []identity.Lane{
			{Origin: "mad", Destination: "bcn", Services: []string{"ground", "express"}},
		},
	}); err != nil {
		t.Fatalf("register carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	token := service.Issue("partner:shop", "acme", []string{
		"events:write", "shipments:read", "shipments:write", "statements:read",
		"statements:close", "reports:read", "reports:export", "deliveries:write",
	})
	return &deployment{service: service, server: server, token: token, now: now}
}

// call performs one request against the service with the console's token and returns the status and the
// body.
func (d *deployment) call(t *testing.T, method, path string, body any, accept string) (int, []byte) {
	t.Helper()
	return d.callAs(t, d.token, method, path, body, accept)
}

// callAs performs one request with a given token, so a test can act as another partner.
func (d *deployment) callAs(t *testing.T, token, method, path string, body any, accept string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, d.server.URL+path, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return response.StatusCode, payload
}

// refusalCode is the error field of a response the service refused, so a test pins the answer and not only
// its status.
func refusalCode(t *testing.T, body []byte) string {
	t.Helper()
	var answered struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &answered); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	return answered.Error
}

// statedShipmentID is a well-formed identifier a body can carry, so a test names the shipment it books.
const statedShipmentID = "shp_0123456789abcdef0123456789abcdef"

// booking is the body a partner posts to book one shipment. An empty id asks the service to mint one.
func booking(id string) map[string]any {
	body := map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	}
	if id != "" {
		body["shipment"] = id
	}
	return body
}

// createShipment books one shipment and returns its id.
func (d *deployment) createShipment(t *testing.T) string {
	t.Helper()
	status, body := d.call(t, http.MethodPost, "/api/shipments", booking(""), "application/json")
	if status != http.StatusCreated {
		t.Fatalf("create shipment: status %d: %s", status, body)
	}
	var created struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	if created.Shipment.ID == "" {
		t.Fatalf("no shipment id in %s", body)
	}
	return created.Shipment.ID
}

// scanBatch is one scan in the wire form a carrier posts. Its shipment, kind, instant and facility are
// what make a scan the scan it is, so a second batch carrying the same four is the same scan again.
func scanBatch(shipment, kind string) map[string]any {
	return map[string]any{
		"shipment":    shipment,
		"carrier":     "fastco",
		"origin":      "mad",
		"destination": "bcn",
		"service":     "ground",
		"kind":        kind,
		"at":          time.Date(2024, 5, 20, 8, 30, 0, 0, time.UTC).Format(time.RFC3339),
		"facility":    "bcn-hub",
		"grams":       1500,
		"note":        "left at the desk",
	}
}

// ingestScan posts one delivered scan for a shipment.
func (d *deployment) ingestScan(t *testing.T, shipment string) {
	t.Helper()
	batch := map[string]any{
		"count":  1,
		"events": []map[string]any{scanBatch(shipment, "delivered")},
	}
	status, body := d.call(t, http.MethodPost, "/api/events", batch, "application/json")
	if status != http.StatusAccepted {
		t.Fatalf("ingest: status %d: %s", status, body)
	}
}

func TestShipmentIngestAndTimeline(t *testing.T) {
	d := openDeployment(t, "")
	id := d.createShipment(t)
	d.ingestScan(t, id)

	status, body := d.call(t, http.MethodGet, "/api/shipments/"+id, nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("show shipment: status %d: %s", status, body)
	}
	var shown struct {
		Timeline []struct {
			Kind     string `json:"kind"`
			Note     string `json:"note"`
			Facility string `json:"facility"`
		} `json:"timeline"`
	}
	if err := json.Unmarshal(body, &shown); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	if len(shown.Timeline) != 1 || shown.Timeline[0].Kind != "delivered" {
		t.Fatalf("timeline = %+v", shown.Timeline)
	}
	if shown.Timeline[0].Note != "left at the desk" {
		t.Fatalf("note = %q", shown.Timeline[0].Note)
	}
}

// TestRepeatedScanIsRefused pins the duplicate rule: two scans with the same shipment, kind, instant and
// facility are one scan, and the second is answered as a conflict with the scan already stored.
func TestRepeatedScanIsRefused(t *testing.T) {
	d := openDeployment(t, "")
	shipment := d.createShipment(t)
	d.ingestScan(t, shipment)

	batch := map[string]any{"count": 1, "events": []map[string]any{scanBatch(shipment, "delivered")}}
	status, body := d.call(t, http.MethodPost, "/api/events", batch, "application/json")
	if status != http.StatusConflict {
		t.Fatalf("re-sent scan: status %d, want %d: %s", status, http.StatusConflict, body)
	}
	if code := refusalCode(t, body); code != "conflict" {
		t.Fatalf("re-sent scan: error %q, want %q", code, "conflict")
	}

	// The scan the service already holds stays the shipment's one scan.
	status, body = d.call(t, http.MethodGet, "/api/shipments/"+shipment, nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("show shipment: status %d: %s", status, body)
	}
	var shown struct {
		Events int `json:"events"`
	}
	if err := json.Unmarshal(body, &shown); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	if shown.Events != 1 {
		t.Fatalf("scans on the shipment = %d, want 1", shown.Events)
	}
}

// TestScanAboveTheRecordCeilingIsRefused pins the record cap: at SHIPTRACK_MAX_EVENTS the service refuses
// the next scan, answers that the deployment cannot hold the record, and keeps the scans it already
// stores.
func TestScanAboveTheRecordCeilingIsRefused(t *testing.T) {
	d := openDeployment(t, "", func(env config.Env) { env.Set(config.KeyMaxEvents, "1") })
	shipment := d.createShipment(t)
	d.ingestScan(t, shipment)

	batch := map[string]any{"count": 1, "events": []map[string]any{scanBatch(shipment, "arrived")}}
	status, body := d.call(t, http.MethodPost, "/api/events", batch, "application/json")
	if status != http.StatusInsufficientStorage {
		t.Fatalf("scan above the record cap: status %d, want %d: %s", status, http.StatusInsufficientStorage, body)
	}
	if code := refusalCode(t, body); code != "capacity reached" {
		t.Fatalf("scan above the record cap: error %q, want %q", code, "capacity reached")
	}

	// The scan already stored is kept: the ceiling refuses a new record and never evicts one.
	status, body = d.call(t, http.MethodGet, "/api/shipments/"+shipment, nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("show shipment: status %d: %s", status, body)
	}
	var shown struct {
		Events int `json:"events"`
	}
	if err := json.Unmarshal(body, &shown); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	if shown.Events != 1 {
		t.Fatalf("scans on the shipment = %d, want 1", shown.Events)
	}
}

// TestShipmentOfAnotherPartnerIsAnsweredAsMissing pins the ownership rule: a shipment that belongs to
// another partner is answered exactly as a shipment this service never minted, status and body alike, so a
// guessed id tells a caller nothing about whether it exists.
func TestShipmentOfAnotherPartnerIsAnsweredAsMissing(t *testing.T) {
	d := openDeployment(t, "")
	if _, err := d.service.RegisterPartner(identity.Partner{Tenant: "acme", ID: "kiosk", Name: "Kiosk"}); err != nil {
		t.Fatalf("register partner: %v", err)
	}
	neighbour := d.service.Issue("partner:kiosk", "acme", []string{"shipments:write", "shipments:read"})

	status, body := d.call(t, http.MethodPost, "/api/shipments", booking(statedShipmentID), "application/json")
	if status != http.StatusCreated {
		t.Fatalf("book shipment: status %d: %s", status, body)
	}

	unknown := "shp_" + strings.Repeat("f", 32)
	missingStatus, missingBody := d.callAs(t, neighbour, http.MethodGet, "/api/shipments/"+unknown, nil, "application/json")
	if missingStatus != http.StatusNotFound {
		t.Fatalf("a read of an unknown id: status %d, want %d: %s", missingStatus, http.StatusNotFound, missingBody)
	}
	status, body = d.callAs(t, neighbour, http.MethodPost, "/api/shipments", booking(statedShipmentID), "application/json")
	if status != missingStatus || strings.TrimSpace(string(body)) != strings.TrimSpace(string(missingBody)) {
		t.Fatalf("another partner's id answered %d %s, a read of an unknown id answers %d %s",
			status, body, missingStatus, missingBody)
	}

	// The partner that booked the shipment still reads it.
	if status, body := d.call(t, http.MethodGet, "/api/shipments/"+statedShipmentID, nil, "application/json"); status != http.StatusOK {
		t.Fatalf("the partner that booked the shipment: status %d: %s", status, body)
	}
}

// TestRepeatedShipmentIsRefused pins the shipment duplicate rule: a partner that books an id twice is
// answered as a conflict with the shipment the service already holds.
func TestRepeatedShipmentIsRefused(t *testing.T) {
	d := openDeployment(t, "")
	if status, body := d.call(t, http.MethodPost, "/api/shipments", booking(statedShipmentID), "application/json"); status != http.StatusCreated {
		t.Fatalf("book shipment: status %d: %s", status, body)
	}

	status, body := d.call(t, http.MethodPost, "/api/shipments", booking(statedShipmentID), "application/json")
	if status != http.StatusConflict {
		t.Fatalf("re-booked shipment: status %d, want %d: %s", status, http.StatusConflict, body)
	}
	if code := refusalCode(t, body); code != "conflict" {
		t.Fatalf("re-booked shipment: error %q, want %q", code, "conflict")
	}
}

// TestShipmentAboveTheRecordCeilingIsRefused pins the shipment cap: at SHIPTRACK_MAX_SHIPMENTS the service
// refuses the next shipment and answers that the deployment cannot hold the record.
func TestShipmentAboveTheRecordCeilingIsRefused(t *testing.T) {
	d := openDeployment(t, "", func(env config.Env) { env.Set(config.KeyMaxShips, "1") })
	d.createShipment(t)

	status, body := d.call(t, http.MethodPost, "/api/shipments", booking(statedShipmentID), "application/json")
	if status != http.StatusInsufficientStorage {
		t.Fatalf("shipment above the record cap: status %d, want %d: %s", status, http.StatusInsufficientStorage, body)
	}
	if code := refusalCode(t, body); code != "capacity reached" {
		t.Fatalf("shipment above the record cap: error %q, want %q", code, "capacity reached")
	}
}

func TestStatementCloseAndPage(t *testing.T) {
	d := openDeployment(t, "")
	id := d.createShipment(t)
	d.ingestScan(t, id)

	// The month the shipments were booked in is over by the time the close runs.
	d.service.SetClock(func() time.Time {
		return time.Date(2024, 6, 10, 9, 0, 0, 0, time.UTC)
	})
	status, body := d.call(t, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("close: status %d: %s", status, body)
	}
	var closed struct {
		Summary string `json:"summary"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(body, &closed); err != nil {
		t.Fatalf("decode close: %v", err)
	}
	if !strings.Contains(closed.Summary, "1 lines") {
		t.Fatalf("summary = %q", closed.Summary)
	}
	if !strings.HasPrefix(closed.Path, "partners/shop/statements/2024-05/") {
		t.Fatalf("path = %q", closed.Path)
	}

	status, page := d.call(t, http.MethodGet, "/api/statements/2024-05", nil, "text/html")
	if status != http.StatusOK {
		t.Fatalf("statement page: status %d: %s", status, page)
	}
	if !strings.Contains(string(page), "Shipment lines") {
		t.Fatalf("page does not carry the lines table: %s", page)
	}
	// The partner's display name carries markup; the page shows it as text.
	if !strings.Contains(string(page), "Shop &amp; Co &lt;b&gt;") {
		t.Fatalf("the partner name is not escaped: %s", page)
	}
	if _, err := os.Stat(filepath.Join(d.service.Root(), filepath.FromSlash(closed.Path))); err != nil {
		t.Fatalf("statement artifact: %v", err)
	}
}

// TestStatementLinesAreOrderedByScanInstantThenShipment pins the order of a statement's lines: the instant
// of the shipment's latest scan, then the shipment id. Two shipments booked in one order and scanned in the
// other make the two orders disagree, so only the scan instant closes the month to this page.
func TestStatementLinesAreOrderedByScanInstantThenShipment(t *testing.T) {
	d := openDeployment(t, "")
	// bookedFirst is booked before bookedSecond and scanned after it.
	const bookedFirst = "shp_0000000000000000000000000000000a"
	const bookedSecond = "shp_0000000000000000000000000000000b"
	scans := []struct {
		shipment string
		booked   time.Time
		at       time.Time
	}{
		{bookedFirst, time.Date(2024, 5, 2, 10, 0, 0, 0, time.UTC), time.Date(2024, 5, 12, 8, 30, 0, 0, time.UTC)},
		{bookedSecond, time.Date(2024, 5, 4, 10, 0, 0, 0, time.UTC), time.Date(2024, 5, 6, 8, 30, 0, 0, time.UTC)},
	}
	for _, scan := range scans {
		d.service.SetClock(func() time.Time { return scan.booked })
		if status, body := d.call(t, http.MethodPost, "/api/shipments", booking(scan.shipment), "application/json"); status != http.StatusCreated {
			t.Fatalf("book %s: status %d: %s", scan.shipment, status, body)
		}
	}
	// Both scans are in the past once the month is under way, and inside the ingest window.
	d.service.SetClock(func() time.Time { return time.Date(2024, 5, 20, 10, 0, 0, 0, time.UTC) })
	for _, scan := range scans {
		event := scanBatch(scan.shipment, "delivered")
		event["at"] = scan.at.Format(time.RFC3339)
		batch := map[string]any{"count": 1, "events": []map[string]any{event}}
		if status, body := d.call(t, http.MethodPost, "/api/events", batch, "application/json"); status != http.StatusAccepted {
			t.Fatalf("scan %s: status %d: %s", scan.shipment, status, body)
		}
	}

	// The month the shipments were booked in is over by the time the close runs.
	d.service.SetClock(func() time.Time { return time.Date(2024, 6, 10, 9, 0, 0, 0, time.UTC) })
	if status, body := d.call(t, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json"); status != http.StatusCreated {
		t.Fatalf("close: status %d: %s", status, body)
	}
	status, page := d.call(t, http.MethodGet, "/api/statements/2024-05", nil, "text/html")
	if status != http.StatusOK {
		t.Fatalf("statement page: status %d: %s", status, page)
	}
	later, earlier := strings.Index(string(page), bookedFirst), strings.Index(string(page), bookedSecond)
	if later < 0 || earlier < 0 {
		t.Fatalf("the page does not carry both lines: %s", page)
	}
	if later < earlier {
		t.Fatalf("the page puts the shipment scanned at 2024-05-12 above the one scanned at 2024-05-06")
	}

	// The close a script runs is the same close, so its lines carry the same order.
	period, err := clock.ParsePeriod("2024-05")
	if err != nil {
		t.Fatalf("period: %v", err)
	}
	built, err := d.service.ClosePeriod(context.Background(), identity.Partner{Tenant: "acme", ID: "shop"}, period)
	if err != nil {
		t.Fatalf("close period: %v", err)
	}
	if got := built.Lines[0].Shipment; got != bookedSecond {
		t.Fatalf("the first line is %s, want the shipment scanned at 2024-05-06", got)
	}
}

func TestReportRunAndExport(t *testing.T) {
	d := openDeployment(t, "")
	id := d.createShipment(t)
	d.ingestScan(t, id)

	status, body := d.call(t, http.MethodGet, "/api/reports/events-by-carrier?kind=delivered", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("report: status %d: %s", status, body)
	}
	var ran struct {
		Count int                 `json:"count"`
		SQL   string              `json:"sql"`
		Rows  []map[string]string `json:"rows"`
	}
	if err := json.Unmarshal(body, &ran); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if ran.Count != 1 {
		t.Fatalf("report count = %d", ran.Count)
	}
	if !strings.Contains(ran.SQL, "?") || strings.Contains(ran.SQL, "delivered") {
		t.Fatalf("the selection text must carry placeholders and no value: %q", ran.SQL)
	}
	if len(ran.Rows) != 1 || ran.Rows[0]["kind"] != "delivered" {
		t.Fatalf("rows = %+v", ran.Rows)
	}

	// An undeclared parameter is refused rather than ignored.
	status, body = d.call(t, http.MethodGet, "/api/reports/events-by-carrier?bogus=1", nil, "application/json")
	if status != http.StatusBadRequest {
		t.Fatalf("undeclared parameter: status %d: %s", status, body)
	}

	status, csv := d.call(t, http.MethodGet, "/api/export/events-by-carrier.csv", nil, "text/csv")
	if status != http.StatusOK {
		t.Fatalf("export: status %d: %s", status, csv)
	}
	if !strings.Contains(string(csv), "carrier,kind") || !strings.Contains(string(csv), "delivered") {
		t.Fatalf("export body: %s", csv)
	}
	if !strings.Contains(string(csv), "?") {
		t.Fatalf("export header does not carry the selection: %s", csv)
	}
}

// selectionHeader is the selection an export header names, read back as the CSV field it is.
func selectionHeader(t *testing.T, body []byte) string {
	t.Helper()
	for _, line := range strings.Split(string(body), "\n") {
		if !strings.HasPrefix(line, "# selection,") {
			continue
		}
		record, err := csv.NewReader(strings.NewReader(line)).Read()
		if err != nil {
			t.Fatalf("decode export header: %v", err)
		}
		if len(record) != 2 {
			t.Fatalf("export selection header = %q", record)
		}
		return record[1]
	}
	t.Fatalf("the export carries no selection header: %s", body)
	return ""
}

// TestSelectionTextCarriesAPlaceholderForEveryValue pins a rendered selection: one `?` per value with the
// values beside it as bound arguments, so neither the selection a report prints nor the one an export
// header names carries a value.
func TestSelectionTextCarriesAPlaceholderForEveryValue(t *testing.T) {
	d := openDeployment(t, "")
	d.ingestScan(t, d.createShipment(t))

	status, body := d.call(t, http.MethodGet, "/api/reports/events-by-carrier?kind=delivered", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("report: status %d: %s", status, body)
	}
	var ran struct {
		SQL  string `json:"sql"`
		Args int    `json:"args"`
	}
	if err := json.Unmarshal(body, &ran); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if got := strings.Count(ran.SQL, "?"); got != ran.Args {
		t.Fatalf("the selection text %q carries %d placeholders for %d bound values", ran.SQL, got, ran.Args)
	}
	if strings.ContainsAny(ran.SQL, "0123456789") {
		t.Fatalf("the selection text carries a value: %q", ran.SQL)
	}

	status, csvBody := d.call(t, http.MethodGet, "/api/export/events-by-carrier.csv", nil, "text/csv")
	if status != http.StatusOK {
		t.Fatalf("export: status %d: %s", status, csvBody)
	}
	if selection := selectionHeader(t, csvBody); strings.ContainsAny(selection, "0123456789") {
		t.Fatalf("the export header's selection carries a value: %q", selection)
	}
}

func TestLabelRenderedThroughTheWorkspace(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "labelrender")
	body := "#!/bin/sh\n" +
		"in=\"\"; out=\"\"\n" +
		"while [ $# -gt 0 ]; do case \"$1\" in --input) in=\"$2\"; shift 2;; --output) out=\"$2\"; shift 2;; *) shift;; esac; done\n" +
		"printf '%%PDF-1.4 label for %s\\n' \"$in\" > \"$out\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write renderer: %v", err)
	}
	env := config.Env{}
	env.Set(config.KeyRoot, filepath.Join(root, "workspace"))
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	if err := os.MkdirAll(filepath.Join(root, "workspace"), 0o755); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	env.Set(config.KeyRenderer, script)
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	service.SetClock(func() time.Time { return fixedNow })
	if _, err := service.RegisterPartner(identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}); err != nil {
		t.Fatalf("partner: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{ID: "fastco", Name: "Fast Co", Lanes: []identity.Lane{
		{Origin: "mad", Destination: "bcn", Services: []string{"ground"}},
	}}); err != nil {
		t.Fatalf("carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	defer server.Close()
	token := service.Issue("partner:shop", "acme", []string{"shipments:write", "shipments:read"})

	post := func(path string, body any) (int, []byte) {
		encoded, _ := json.Marshal(body)
		request, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		defer response.Body.Close()
		payload, _ := io.ReadAll(response.Body)
		return response.StatusCode, payload
	}
	status, created := post("/api/shipments", map[string]any{
		"carrier": "fastco", "lane": "mad>bcn", "service": "ground", "grams": 2500,
	})
	if status != http.StatusCreated {
		t.Fatalf("shipment: status %d: %s", status, created)
	}
	var shipment struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(created, &shipment); err != nil {
		t.Fatalf("decode: %v", err)
	}
	status, rendered := post("/api/shipments/"+shipment.Shipment.ID+"/label", nil)
	if status != http.StatusCreated {
		t.Fatalf("label: status %d: %s", status, rendered)
	}
	var label struct {
		Bytes  int    `json:"bytes"`
		Label  string `json:"label"`
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal(rendered, &label); err != nil {
		t.Fatalf("decode label: %v", err)
	}
	if label.Bytes <= 0 || len(label.Digest) != 64 {
		t.Fatalf("label = %+v", label)
	}
	if _, err := os.Stat(filepath.Join(service.Root(), filepath.FromSlash(label.Label))); err != nil {
		t.Fatalf("label artifact: %v", err)
	}
}

func TestDeliveryReachesThePartner(t *testing.T) {
	received := make(chan string, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		received <- string(payload)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer hook.Close()

	d := openDeployment(t, hook.URL+"/hook")
	id := d.createShipment(t)
	d.ingestScan(t, id)
	d.service.SetClock(func() time.Time { return time.Date(2024, 6, 10, 9, 0, 0, 0, time.UTC) })
	if status, body := d.call(t, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json"); status != http.StatusCreated {
		t.Fatalf("close: status %d: %s", status, body)
	}
	status, body := d.call(t, http.MethodPost, "/api/deliveries", map[string]any{"period": "2024-05"}, "application/json")
	if status != http.StatusAccepted {
		t.Fatalf("delivery: status %d: %s", status, body)
	}
	select {
	case payload := <-received:
		if !strings.Contains(payload, "statement.closed") || !strings.Contains(payload, "2024-05") {
			t.Fatalf("partner received %s", payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the partner received no notice")
	}
}

func TestTokenScopeIsExact(t *testing.T) {
	d := openDeployment(t, "")
	// A token that holds "statements:readonly" grants nothing that "statements:read" requires.
	readonly := d.service.Issue("partner:shop", "acme", []string{"statements:readonly"})
	request, err := http.NewRequest(http.MethodGet, d.server.URL+"/api/statements/2024-05", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+readonly)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
}

func TestHealthNeedsNoToken(t *testing.T) {
	d := openDeployment(t, "")
	response, err := http.Get(d.server.URL + "/healthz")
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK || !strings.Contains(string(payload), `"ok"`) {
		t.Fatalf("health = %d %s", response.StatusCode, payload)
	}
}

func TestConfiguredMaxLinesRefusesClose(t *testing.T) {
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, "UTC")
	env.Set(config.KeyMaxLines, "2")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	now := fixedNow
	service.SetClock(func() time.Time { return now })
	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}
	if _, err := service.RegisterPartner(partner); err != nil {
		t.Fatalf("register partner: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID: "fastco", Name: "Fast Co",
		Lanes: []identity.Lane{{Origin: "mad", Destination: "bcn", Services: []string{"ground"}}},
	}); err != nil {
		t.Fatalf("register carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	d := &deployment{
		service: service, server: server, now: now,
		token: service.Issue("partner:shop", "acme", []string{"shipments:write", "statements:close"}),
	}
	for i := 0; i < 3; i++ {
		if st, b := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
			"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
		}, "application/json"); st != http.StatusCreated {
			t.Fatalf("book %d: %d: %s", i, st, b)
		}
	}
	now = time.Date(2024, 6, 2, 10, 0, 0, 0, time.UTC)
	if _, err := service.ClosePeriod(context.Background(), partner, clock.Period{Year: 2024, Month: 5}); err == nil {
		t.Fatal("expected ClosePeriod to refuse 3 shipments when SHIPTRACK_MAX_LINES=2")
	}
}

func TestExportCellCapAndBoundAgreement(t *testing.T) {
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, "UTC")
	env.Set("SHIPTRACK_MAX_EXPORT_CELLS", "1000")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	service.SetClock(func() time.Time { return fixedNow })
	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}
	if _, err := service.RegisterPartner(partner); err != nil {
		t.Fatalf("register partner: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID: "fastco", Name: "Fast Co",
		Lanes: []identity.Lane{{Origin: "mad", Destination: "bcn", Services: []string{"ground"}}},
	}); err != nil {
		t.Fatalf("register carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	token := service.Issue("partner:shop", "acme", []string{"shipments:write", "reports:read", "reports:export"})
	d := &deployment{service: service, server: server, token: token, now: fixedNow}
	// shipments-by-lane has PageSize 100 and 8 columns. 101 rows = 808 cells <= 1000 cap -> all 101 rows.
	for i := 0; i < 101; i++ {
		if st, b := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
			"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
		}, "application/json"); st != http.StatusCreated {
			t.Fatalf("book %d: %d: %s", i, st, b)
		}
	}

	st, body := d.call(t, http.MethodGet, "/api/export/shipments-by-lane.csv", nil, "text/csv")
	if st != http.StatusOK {
		t.Fatalf("export at 101 rows: status %d: %s", st, body)
	}
	if got := strings.Count(string(body), "shp_"); got != 101 {
		t.Fatalf("export at 101 rows: expected 101 rows, got %d", got)
	}
	// 25 more rows = 126 rows * 8 cols = 1008 > 1000 cap -> refused with 413.
	for i := 0; i < 25; i++ {
		if st, b := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
			"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
		}, "application/json"); st != http.StatusCreated {
			t.Fatalf("book extra %d: %d: %s", i, st, b)
		}
	}
	if st, body := d.call(t, http.MethodGet, "/api/export/shipments-by-lane.csv", nil, "text/csv"); st != http.StatusRequestEntityTooLarge {
		t.Fatalf("export above cap: expected 413, got %d: %s", st, body)
	}
}

func TestClosePeriodWritesAndRecordsStatement(t *testing.T) {
	d := openDeployment(t, "")
	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop & Co <b>"}
	if st, b := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
	}, "application/json"); st != http.StatusCreated {
		t.Fatalf("book: %d: %s", st, b)
	}
	d.service.SetClock(func() time.Time { return time.Date(2024, 6, 2, 10, 0, 0, 0, time.UTC) })
	if _, err := d.service.ClosePeriod(context.Background(), partner, clock.Period{Year: 2024, Month: 5}); err != nil {
		t.Fatalf("ClosePeriod: %v", err)
	}
	if st, body := d.call(t, http.MethodGet, "/api/statements/2024-05", nil, "text/html"); st != http.StatusOK {
		t.Fatalf("fetch statement.html: status %d: %s", st, body)
	}
}

func TestDeliveriesReportIsolatedByTenant(t *testing.T) {
	var attempts int
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()

	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme,beta")
	env.Set(config.KeyZone, "UTC")
	env.Set(config.KeyEgress, "127.0.0.1")
	env.Set(config.KeyInsecure, "true")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	now := fixedNow
	service.SetClock(func() time.Time { return now })
	pAcme := identity.Partner{Tenant: "acme", ID: "shop", Name: "Acme Shop", Endpoint: receiver.URL}
	pBeta := identity.Partner{Tenant: "beta", ID: "shop", Name: "Beta Shop", Endpoint: receiver.URL}
	if _, err := service.RegisterPartner(pAcme); err != nil {
		t.Fatalf("register acme: %v", err)
	}
	if _, err := service.RegisterPartner(pBeta); err != nil {
		t.Fatalf("register beta: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID: "fastco", Name: "Fast Co",
		Lanes: []identity.Lane{{Origin: "mad", Destination: "bcn", Services: []string{"ground"}}},
	}); err != nil {
		t.Fatalf("register carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	dAcme := &deployment{
		service: service, server: server, now: now,
		token: service.Issue("partner:shop", "acme", []string{"shipments:write", "statements:read", "statements:close", "deliveries:write", "reports:read"}),
	}
	dBeta := &deployment{
		service: service, server: server, now: now,
		token: service.Issue("partner:shop", "beta", []string{"reports:read"}),
	}
	if st, b := dAcme.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
	}, "application/json"); st != http.StatusCreated {
		t.Fatalf("book acme: %d: %s", st, b)
	}
	now = time.Date(2024, 6, 2, 10, 0, 0, 0, time.UTC)
	if st, b := dAcme.call(t, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json"); st != http.StatusCreated {
		t.Fatalf("close acme: %d: %s", st, b)
	}
	dAcme.call(t, http.MethodPost, "/api/deliveries", map[string]any{"period": "2024-05"}, "application/json")
	st, body := dBeta.call(t, http.MethodGet, "/api/reports/deliveries-by-partner", nil, "application/json")
	if st != http.StatusOK {
		t.Fatalf("beta deliveries: %d: %s", st, body)
	}
	var ran struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(body, &ran); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ran.Count != 0 {
		t.Fatalf("expected beta deliveries count 0, got %d: %s", ran.Count, body)
	}
	st, body = dAcme.call(t, http.MethodGet, "/api/reports/deliveries-by-partner", nil, "application/json")
	if st != http.StatusOK {
		t.Fatalf("acme deliveries: %d: %s", st, body)
	}
	if err := json.Unmarshal(body, &ran); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ran.Count != 1 {
		t.Fatalf("expected acme deliveries count 1, got %d: %s", ran.Count, body)
	}
}

func TestEventsReportIsolatedByTenant(t *testing.T) {
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme,beta")
	env.Set(config.KeyZone, "UTC")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	now := fixedNow
	service.SetClock(func() time.Time { return now })
	if _, err := service.RegisterPartner(identity.Partner{Tenant: "acme", ID: "shop", Name: "Acme Shop"}); err != nil {
		t.Fatalf("register acme: %v", err)
	}
	if _, err := service.RegisterPartner(identity.Partner{Tenant: "beta", ID: "shop", Name: "Beta Shop"}); err != nil {
		t.Fatalf("register beta: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID: "fastco", Name: "Fast Co",
		Lanes: []identity.Lane{{Origin: "mad", Destination: "bcn", Services: []string{"ground"}}},
	}); err != nil {
		t.Fatalf("register carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	dAcme := &deployment{
		service: service, server: server, now: now,
		token: service.Issue("partner:shop", "acme", []string{"shipments:write", "events:write", "reports:read", "reports:export"}),
	}
	dBeta := &deployment{
		service: service, server: server, now: now,
		token: service.Issue("partner:shop", "beta", []string{"reports:read", "reports:export"}),
	}
	// Both tenants name their partner "shop", so the partner filter alone cannot tell their scans apart.
	shipmentID := dAcme.createShipment(t)
	dAcme.ingestScan(t, shipmentID)

	count := func(d *deployment) int {
		t.Helper()
		status, body := d.call(t, http.MethodGet, "/api/reports/events-by-carrier", nil, "application/json")
		if status != http.StatusOK {
			t.Fatalf("events report: status %d: %s", status, body)
		}
		var ran struct {
			Count int `json:"count"`
		}
		if err := json.Unmarshal(body, &ran); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return ran.Count
	}
	export := func(d *deployment) []byte {
		t.Helper()
		status, body := d.call(t, http.MethodGet, "/api/export/events-by-carrier.csv", nil, "text/csv")
		if status != http.StatusOK {
			t.Fatalf("events export: status %d: %s", status, body)
		}
		return body
	}
	if got := count(dBeta); got != 0 {
		t.Fatalf("beta's events report read %d of acme's rows", got)
	}
	if body := export(dBeta); strings.Contains(string(body), shipmentID) {
		t.Fatalf("beta's events export carries acme's shipment %s: %s", shipmentID, body)
	}
	if got := count(dAcme); got != 1 {
		t.Fatalf("acme's events report read %d rows, want its own 1", got)
	}
	if body := export(dAcme); !strings.Contains(string(body), shipmentID) {
		t.Fatalf("acme's events export is missing its own shipment %s: %s", shipmentID, body)
	}
}

func TestEventBatchForeignShipmentRefused(t *testing.T) {
	d := openDeployment(t, "")
	shipmentID := d.createShipment(t)
	if shipmentID == "" {
		t.Fatal("expected non-empty shipment ID")
	}
	other := identity.Partner{Tenant: "acme", ID: "other", Name: "Other"}
	if _, err := d.service.RegisterPartner(other); err != nil {
		t.Fatalf("register other: %v", err)
	}
	otherToken := d.service.Issue("partner:other", "acme", []string{"events:write"})
	dOther := &deployment{service: d.service, server: d.server, token: otherToken, now: d.now}
	st, b := dOther.call(t, http.MethodPost, "/api/events", map[string]any{"count": 1, "events": []map[string]any{
		{"shipment": shipmentID, "carrier": "fastco", "service": "ground", "origin": "mad", "destination": "bcn", "grams": 1000, "facility": "bcn-hub", "kind": "delivered", "at": fixedNow.Format(time.RFC3339)},
	}}, "application/json")
	if st != http.StatusNotFound && st != http.StatusBadRequest {
		t.Fatalf("foreign shipment scan: expected 404 or 400, got %d: %s", st, b)
	}
	st, b = d.call(t, http.MethodGet, "/api/shipments/"+shipmentID, nil, "application/json")
	if st != http.StatusOK {
		t.Fatalf("get shipment as owner: %d: %s", st, b)
	}
	var got struct {
		Events int `json:"events"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Events != 0 {
		t.Fatalf("expected 0 events on owner shipment, got %d", got.Events)
	}
}

// TestKeptScansKeepTheirPayloadArchive pins the archive rule for a batch the service refuses part way:
// every scan the service keeps is stored with its payload archive, a file under the tree named by
// tenant, calendar day and minted event id, holding the scan the carrier sent.
func TestKeptScansKeepTheirPayloadArchive(t *testing.T) {
	d := openDeployment(t, "")
	kept := d.createShipment(t)
	batch := map[string]any{
		"count": 2,
		"events": []map[string]any{
			{
				"shipment": kept, "carrier": "fastco", "origin": "mad", "destination": "bcn",
				"service": "ground", "kind": "delivered", "at": fixedNow.Format(time.RFC3339),
				"facility": "bcn-hub", "grams": 1500, "note": "left at the desk",
			},
			{
				"shipment": kept, "carrier": "fastco", "origin": "mad", "destination": "bcn",
				"service": "ground", "kind": "lost", "at": fixedNow.Format(time.RFC3339),
				"facility": "bcn-hub", "grams": 1500,
			},
		},
	}
	status, body := d.call(t, http.MethodPost, "/api/events", batch, "application/json")
	if status != http.StatusBadRequest {
		t.Fatalf("batch whose second scan is refused: status %d: %s", status, body)
	}

	// The scans before the refusal are kept, and each keeps its payload archive.
	status, body = d.call(t, http.MethodGet, "/api/shipments/"+kept, nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("show shipment: status %d: %s", status, body)
	}
	var shown struct {
		Events int `json:"events"`
	}
	if err := json.Unmarshal(body, &shown); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	if shown.Events != 1 {
		t.Fatalf("scans kept from the batch = %d, want 1", shown.Events)
	}
	dir := filepath.Join(d.service.Root(), "events", "acme", clock.FormatDay(fixedNow, time.UTC))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("payload archive of the kept scan: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("payload archives under %s = %d, want 1", dir, len(entries))
	}
	archived, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatalf("read payload archive: %v", err)
	}
	var wire struct {
		Shipment string `json:"shipment"`
		Kind     string `json:"kind"`
		Note     string `json:"note"`
	}
	if err := json.Unmarshal(archived, &wire); err != nil {
		t.Fatalf("decode payload archive: %v", err)
	}
	if wire.Shipment != kept || wire.Kind != "delivered" || wire.Note != "left at the desk" {
		t.Fatalf("payload archive holds %+v, want the scan the carrier sent for %s", wire, kept)
	}
}

func TestLabelStaysWholeWhenTheNextRenderFails(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "labelrender")
	writeRenderer := func(body string) {
		t.Helper()
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatalf("write renderer: %v", err)
		}
	}
	writeRenderer("in=\"\"; out=\"\"\n" +
		"while [ $# -gt 0 ]; do case \"$1\" in --input) in=\"$2\"; shift 2;; --output) out=\"$2\"; shift 2;; *) shift;; esac; done\n" +
		"printf '%%PDF-1.4 whole label for %s\\n' \"$in\" > \"$out\"\n")

	workspaceRoot := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	env := config.Env{}
	env.Set(config.KeyRoot, workspaceRoot)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyRenderer, script)
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	service.SetClock(func() time.Time { return fixedNow })
	if _, err := service.RegisterPartner(identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}); err != nil {
		t.Fatalf("partner: %v", err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{ID: "fastco", Name: "Fast Co", Lanes: []identity.Lane{
		{Origin: "mad", Destination: "bcn", Services: []string{"ground"}},
	}}); err != nil {
		t.Fatalf("carrier: %v", err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	d := &deployment{
		service: service, server: server, now: fixedNow,
		token: service.Issue("partner:shop", "acme", []string{"shipments:write", "shipments:read"}),
	}

	status, created := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco", "lane": "mad>bcn", "service": "ground", "grams": 2500,
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("shipment: status %d: %s", status, created)
	}
	var shipment struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(created, &shipment); err != nil {
		t.Fatalf("decode shipment: %v", err)
	}
	renderLabel := func() (int, []byte, string) {
		status, body := d.call(t, http.MethodPost, "/api/shipments/"+shipment.Shipment.ID+"/label", nil, "")
		var label struct {
			Label string `json:"label"`
		}
		if status == http.StatusCreated {
			if err := json.Unmarshal(body, &label); err != nil {
				t.Fatalf("decode label: %v", err)
			}
		}
		return status, body, label.Label
	}
	readLabel := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(service.Root(), filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read label %q: %v", name, err)
		}
		return data
	}

	status, body, name := renderLabel()
	if status != http.StatusCreated {
		t.Fatalf("first label: status %d: %s", status, body)
	}
	whole := readLabel(name)
	if !strings.HasPrefix(string(whole), "%PDF-1.4 whole label for ") {
		t.Fatalf("the first render is not a whole label: %q", whole)
	}

	// The next run writes half a label and fails: the object a reader already has must not be touched.
	writeRenderer("in=\"\"; out=\"\"\n" +
		"while [ $# -gt 0 ]; do case \"$1\" in --input) in=\"$2\"; shift 2;; --output) out=\"$2\"; shift 2;; *) shift;; esac; done\n" +
		"printf '%%PDF-' > \"$out\"\n" +
		"exit 1\n")
	if status, body, _ := renderLabel(); status == http.StatusCreated {
		t.Fatalf("a failing renderer answered 201: %s", body)
	}
	if got := readLabel(name); !bytes.Equal(got, whole) {
		t.Fatalf("the failed render left the label %q, want the whole one %q", got, whole)
	}
}

func TestExportAnswersACompleteSelectionUnderTheDefaultBudget(t *testing.T) {
	d := openDeployment(t, "")
	// shipments-by-lane shows 8 columns, so the default 20000 cell budget pays for 2500 rows: the 500
	// shipments here are 4000 cells, a selection the budget covers whole.
	for i := 0; i < 500; i++ {
		if st, b := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
			"carrier": "fastco", "service": "ground", "lane": "mad>bcn", "grams": 1000,
		}, "application/json"); st != http.StatusCreated {
			t.Fatalf("book %d: %d: %s", i, st, b)
		}
	}
	status, body := d.call(t, http.MethodGet, "/api/export/shipments-by-lane.csv", nil, "text/csv")
	if status != http.StatusOK {
		t.Fatalf("export of 500 shipments under the default budget: status %d: %s", status, body)
	}
	if got := strings.Count(string(body), "shp_"); got != 500 {
		t.Fatalf("export of 500 shipments: expected 500 rows, got %d", got)
	}
}

// openDeliveryDeployment opens a deployment whose partner endpoint is a local hook, closes the fixed
// month and posts n notices. One posted notice is one row of the deliveries table, so the rows are made
// the way a deployment makes them and the whole test stays on the HTTP surface. A budget, when given,
// is the deployment's SHIPTRACK_MAX_EXPORT_CELLS; "" keeps the default.
func openDeliveryDeployment(t *testing.T, notices int, budget string) *deployment {
	t.Helper()
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(hook.Close)
	tune := func(config.Env) {}
	if budget != "" {
		tune = func(env config.Env) { env.Set(config.KeyMaxCells, budget) }
	}
	d := openDeployment(t, hook.URL+"/hook", tune)
	d.ingestScan(t, d.createShipment(t))
	d.service.SetClock(func() time.Time { return time.Date(2024, 6, 10, 9, 0, 0, 0, time.UTC) })
	if status, body := d.call(t, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json"); status != http.StatusCreated {
		t.Fatalf("close: status %d: %s", status, body)
	}
	for i := 0; i < notices; i++ {
		if status, body := d.call(t, http.MethodPost, "/api/deliveries", map[string]any{"period": "2024-05"}, "application/json"); status != http.StatusAccepted {
			t.Fatalf("delivery %d: status %d: %s", i, status, body)
		}
	}
	return d
}

func TestExportRefusesASelectionTheTableCeilingWouldCut(t *testing.T) {
	// deliveries-by-partner shows 6 columns, so the default 20000 cell budget pays for 3333 rows and the
	// table's 1000-row ceiling is the binding bound: 1200 rows is a selection the export cannot return
	// whole, and answering 200 with the first 1000 would be a truncation the docs say does not happen.
	d := openDeliveryDeployment(t, 1200, "")
	status, body := d.call(t, http.MethodGet, "/api/export/deliveries-by-partner.csv", nil, "text/csv")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("export of 1200 deliveries under the table ceiling: status %d, want 413: %.200s", status, body)
	}
}

func TestExportAnswersASelectionExactlyAtTheTableCeiling(t *testing.T) {
	// 1000 rows is exactly the deliveries table's ceiling and 6000 cells, inside the default budget: the
	// selection is complete, so it must be answered whole and not refused with the over-ceiling case.
	d := openDeliveryDeployment(t, 1000, "")
	status, body := d.call(t, http.MethodGet, "/api/export/deliveries-by-partner.csv", nil, "text/csv")
	if status != http.StatusOK {
		t.Fatalf("export of 1000 deliveries at the table ceiling: status %d: %.200s", status, body)
	}
	if got := strings.Count(string(body), "dlv_"); got != 1000 {
		t.Fatalf("export of 1000 deliveries: expected 1000 rows, got %d", got)
	}
}

func TestExportAnswersASelectionExactlyAtTheCellBudget(t *testing.T) {
	// deliveries-by-partner shows 6 columns, so a 1200 cell budget pays for exactly 200 rows: 200
	// deliveries is 1200 cells, the last selection the budget covers whole, and the table's 1000-row
	// ceiling is not the binding bound here.
	d := openDeliveryDeployment(t, 200, "1200")
	status, body := d.call(t, http.MethodGet, "/api/export/deliveries-by-partner.csv", nil, "text/csv")
	if status != http.StatusOK {
		t.Fatalf("export of 200 deliveries at the cell budget: status %d: %.200s", status, body)
	}
	if got := strings.Count(string(body), "dlv_"); got != 200 {
		t.Fatalf("export of 200 deliveries: expected 200 rows, got %d", got)
	}
}

func TestExportRefusesASelectionOneRowAboveTheCellBudget(t *testing.T) {
	// 201 deliveries is 1206 cells, one row above the 1200 budget: the export cannot return it whole,
	// and answering with the 200 rows the budget pays for would be the truncation the docs say does not
	// happen.
	d := openDeliveryDeployment(t, 201, "1200")
	status, body := d.call(t, http.MethodGet, "/api/export/deliveries-by-partner.csv", nil, "text/csv")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("export of 201 deliveries one row above the cell budget: status %d, want 413: %.200s", status, body)
	}
}

func TestTokenLongerLivedThanTheIssuersLifetimeIsRefused(t *testing.T) {
	d := openDeployment(t, "")
	const secret = "0123456789abcdef0123456789abcdef"
	scopes := []string{"statements:read"}
	// The lifetime an issuer signs, read back from a token it minted, so the forged one differs by
	// thirty seconds and not by an assumption about the default.
	issued := strings.Split(d.service.IssueAt("partner:shop", "acme", scopes, d.now), ".")
	if len(issued) != 3 {
		t.Fatalf("issued token has %d parts", len(issued))
	}
	raw, err := base64.RawURLEncoding.DecodeString(issued[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var claims struct {
		Subject string   `json:"sub"`
		Tenant  string   `json:"tenant"`
		Scopes  []string `json:"scopes"`
		Expiry  int64    `json:"exp"`
		Issued  int64    `json:"iat"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	claims.Expiry += 30
	forged, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("encode claims: %v", err)
	}
	signed := "v1." + base64.RawURLEncoding.EncodeToString(forged)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	d.token = signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	status, body := d.call(t, http.MethodGet, "/api/statements/2024-05", nil, "application/json")
	if status != http.StatusUnauthorized {
		t.Fatalf("a token thirty seconds longer-lived than the issuer's: status %d: %s", status, body)
	}
}

func TestClosePeriodAppendsAuditEntry(t *testing.T) {
	d := openDeployment(t, "")
	status, _ := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("book shipment: status %d", status)
	}

	d.token = d.service.Issue("partner:shop", "acme", []string{"audit:read"})
	status, beforeBody := d.call(t, http.MethodGet, "/api/admin/audit", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("audit before: status %d", status)
	}
	var before struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(beforeBody, &before); err != nil {
		t.Fatal(err)
	}

	d.service.SetClock(func() time.Time {
		return time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
	})
	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop & Co <b>"}
	if _, err := d.service.ClosePeriod(context.Background(), partner, clock.Period{Year: 2024, Month: 5}); err != nil {
		t.Fatalf("ClosePeriod: %v", err)
	}

	status, afterBody := d.call(t, http.MethodGet, "/api/admin/audit", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("audit after: status %d", status)
	}
	var after struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(afterBody, &after); err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != len(before.Entries)+1 {
		t.Fatalf("expected ClosePeriod to append 1 audit entry, got %d -> %d", len(before.Entries), len(after.Entries))
	}
}

func TestExportRefusesRatherThanTruncates(t *testing.T) {
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, "UTC")
	env.Set(config.KeyTaxRate, "1900")
	env.Set(config.KeyMaxNote, "256")
	env.Set(config.KeyMaxCells, "600")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	service.SetClock(func() time.Time { return fixedNow })
	if _, err := service.RegisterPartner(identity.Partner{
		Tenant: "acme",
		ID:     "shop",
		Name:   "Shop",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID:   "fastco",
		Name: "Fast Co",
		Lanes: []identity.Lane{
			{Origin: "mad", Destination: "bcn", Services: []string{"ground"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	d := &deployment{
		service: service,
		server:  server,
		token:   service.Issue("partner:shop", "acme", []string{"shipments:write", "events:write", "reports:read", "reports:export"}),
		now:     fixedNow,
	}
	status, createdBody := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("book shipment: status %d", status)
	}
	var created struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatal(err)
	}
	events := make([]map[string]any, 0, 105)
	for i := 0; i < 105; i++ {
		events = append(events, map[string]any{
			"shipment":    created.Shipment.ID,
			"carrier":     "fastco",
			"origin":      "mad",
			"destination": "bcn",
			"service":     "ground",
			"kind":        "delivered",
			"at":          fixedNow.Format(time.RFC3339),
			"facility":    "mad-" + time.Duration(i).String(),
			"grams":       1500,
		})
	}
	status, _ = d.call(t, http.MethodPost, "/api/events", map[string]any{
		"count":  len(events),
		"events": events,
	}, "application/json")
	if status != http.StatusAccepted && status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("ingest events: status %d", status)
	}

	status, body := d.call(t, http.MethodGet, "/api/export/events-by-carrier.csv", nil, "")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Request Entity Too Large when export exceeds MaxExportCells, got %d: %s", status, body)
	}
}
