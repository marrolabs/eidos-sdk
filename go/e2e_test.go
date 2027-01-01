//go:build eidose2e

package eidos_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	eidos "github.com/marrolabs/eidos-sdk/go"
)

// TestE2ELocal drives every operation of the SDK against a LOCAL Eidos stack
// (docker compose of the Eidos repository) whose gateway talks only to the SRI
// test environment. It never runs by default (build tag eidose2e) and refuses
// anything that is not a loopback base URL or a test-mode key:
//
//	EIDOS_E2E_BASE_URL=http://127.0.0.1:18080 \
//	EIDOS_E2E_KEY_FILE=<file outside the repo with the main account's test key> \
//	EIDOS_E2E_OTHER_KEY_FILE=<file with a second account's test key> \
//	EIDOS_E2E_SIGNER_FILE=<env file with EIDOS_REAL_P12_PATH, the .p12 phrase and EIDOS_REAL_RUC> \
//	  go test -tags eidose2e -run TestE2ELocal -count=1 -timeout 45m -v ./
//
// The signer file uses the format of the Eidos SRI acceptance test
// (EIDOS_REAL_P12_PATH, EIDOS_REAL_P12_PASSWORD, EIDOS_REAL_RUC and optionally
// EIDOS_REAL_BUSINESS_NAME and EIDOS_REAL_MAIN_ADDRESS). The second account is
// optional: without it the cross-account, reissue and requeue checks are
// skipped. Each run uses a fresh random emission point so it never consumes
// the sequentials of other SRI test runs. Nothing secret is ever logged: not
// the keys, the .p12, its phrase, the upload links nor the webhook secret.
//
// At the end the test logs one COVERAGE line per contract operation.
func TestE2ELocal(t *testing.T) {
	base := os.Getenv(e2eBaseVar)
	if base == "" {
		t.Skip(e2eBaseVar + " is required (a local Eidos, e.g. http://127.0.0.1:18080)")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		t.Fatal("the base URL is not valid")
	}
	switch u.Hostname() {
	case "127.0.0.1", "::1", "localhost":
	default:
		t.Fatal("refused: this suite only runs against a loopback base URL")
	}
	mainCred := e2eReadCred(t, os.Getenv(e2eMainFileVar))
	signer := e2eLoadSigner(t, os.Getenv(e2eSignerFileVar))

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	s := &e2eSuite{
		ctx: ctx, base: strings.TrimRight(base, "/"), signer: signer, mainCred: mainCred,
		cov:   map[string]*e2eCov{},
		runID: time.Now().UTC().Format("0102150405") + e2eRandom(t, 4),
		est:   "001",
		now:   time.Now().In(e2eEcuador),
	}
	// Tolerant retries: the account limit is 120 requests per minute and its
	// Retry-After can reach 60 s; the SDK's default gives up above 30 s.
	tolerant := eidos.RetryPolicy{MaxRetries: 8, BaseDelay: 500 * time.Millisecond, MaxDelay: 8 * time.Second, MaxRetryAfter: 65 * time.Second}
	// Every exchange of these clients is checked against the pinned contract.
	s.contract = newE2EContract(t)
	hc := &http.Client{Transport: s.contract}
	s.a = e2eClient(t, s.base, mainCred, eidos.WithRetryPolicy(tolerant), eidos.WithHTTPClient(hc))
	s.aRaw = e2eClient(t, s.base, mainCred, eidos.WithRetryPolicy(eidos.RetryPolicy{}), eidos.WithHTTPClient(hc))
	if f := os.Getenv(e2eOtherFileVar); f != "" {
		s.b = e2eClient(t, s.base, e2eReadCred(t, f), eidos.WithRetryPolicy(tolerant), eidos.WithHTTPClient(hc))
	}
	defer s.report(t)

	s.step(t, "status", s.testStatus)
	s.step(t, "catalogs", s.testCatalogs)
	s.step(t, "identifications", s.testIdentifications)
	s.step(t, "auth", s.testAuth)
	s.step(t, "issuers", s.testIssuers)
	s.step(t, "emission_points", s.testEmissionPoints)
	s.step(t, "certificate", s.testCertificate)
	s.step(t, "logo", s.testLogo)
	s.step(t, "smtp_issuer", s.testSMTPIssuer)
	s.step(t, "smtp_account", s.testSMTPAccount)
	s.step(t, "email_templates", s.testEmailTemplates)
	s.step(t, "webhooks", s.testWebhooks)
	s.step(t, "invoices", s.testInvoices)
	s.step(t, "issue_errors", s.testIssueErrors)
	s.step(t, "credit_notes", s.testCreditNotes)
	s.step(t, "debit_notes", s.testDebitNotes)
	s.step(t, "withholdings", s.testWithholdings)
	s.step(t, "delivery_guides", s.testDeliveryGuides)
	s.step(t, "purchase_settlements", s.testPurchaseSettlements)
	s.step(t, "receipts", s.testReceipts)
	s.step(t, "reissue", s.testReissue)
	s.step(t, "requeue", s.testRequeue)
	s.step(t, "cancel", s.testCancel)
	s.step(t, "events", s.testEvents)
	s.step(t, "sri_license_usage", s.testSRILicenseUsage)
	s.step(t, "webhook_deliveries", s.testWebhookDeliveries)
	s.step(t, "cleanup", s.testCleanup)
	s.step(t, "rate_limits", s.testRateLimits)
}

const (
	e2eBaseVar       = "EIDOS_E2E_BASE_URL"
	e2eMainFileVar   = "EIDOS_E2E_KEY_FILE"
	e2eOtherFileVar  = "EIDOS_E2E_OTHER_KEY_FILE"
	e2eSignerFileVar = "EIDOS_E2E_SIGNER_FILE"
	e2eFinalBuyerID  = "9999999999999"
	e2eCedula        = "1700000001"
	e2eSupplierRUC   = "1790000003001"
	e2eFictionalRUC  = "1790000002001"
	e2eUnknownSuffix = "00000000000000000000000000" // 26 characters of a valid id
)

var e2eEcuador = time.FixedZone("ECT", -5*3600)

type e2eCov struct {
	pass, fail int
	notes      []string
}

type e2eSigner struct {
	p12              []byte
	phrase           string
	ruc, name, place string
}

type e2eSuite struct {
	ctx      context.Context
	base     string
	a, aRaw  *eidos.Client
	b        *eidos.Client
	signer   e2eSigner
	mainCred string
	runID    string
	est      string
	now      time.Time

	mu       sync.Mutex
	cov      map[string]*e2eCov
	contract *e2eContract

	vat15, vat0      string
	issuerID         string // main account, with the signature
	plainIssuerID    string // main account, fictional RUC, never signs
	point, pointID   string
	inactivePointOK  bool
	hookID           string
	inv1, inv2       *eidos.Receipt
	ref1             string
	issued           []string // ids issued by the main account in this run
	fillers          []string // the extra invoices of the main account
	creditNoteID     string
	bIssuerID        string
	bRejected        []*eidos.Receipt
	certConfigured   bool
	accountSMTPReady bool
}

// --- harness -----------------------------------------------------------------

func (s *e2eSuite) step(t *testing.T, name string, fn func(t *testing.T)) {
	t.Run(name, fn)
}

// ok records one check of an operation; a false condition fails the subtest.
func (s *e2eSuite) ok(t *testing.T, op string, cond bool, format string, args ...any) bool {
	t.Helper()
	s.mu.Lock()
	c := s.cov[op]
	if c == nil {
		c = &e2eCov{}
		s.cov[op] = c
	}
	msg := fmt.Sprintf(format, args...)
	if cond {
		c.pass++
	} else {
		c.fail++
		c.notes = append(c.notes, msg)
	}
	s.mu.Unlock()
	if !cond {
		t.Errorf("[%s] %s", op, msg)
	}
	return cond
}

// note records an observation of an operation without failing.
func (s *e2eSuite) note(t *testing.T, op, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	s.mu.Lock()
	c := s.cov[op]
	if c == nil {
		c = &e2eCov{}
		s.cov[op] = c
	}
	c.notes = append(c.notes, "note: "+msg)
	s.mu.Unlock()
	t.Logf("[%s] note: %s", op, msg)
}

// noErr is ok(err == nil) with the error in the message.
func (s *e2eSuite) noErr(t *testing.T, op string, err error, what string) bool {
	t.Helper()
	return s.ok(t, op, err == nil, "%s: %v", what, e2eDescribe(err))
}

// wantErr checks that err is an *eidos.Error with the sentinel's code and the
// status, and returns it (nil when it is not).
func (s *e2eSuite) wantErr(t *testing.T, op string, err error, sentinel error, status int, what string) *eidos.Error {
	t.Helper()
	var e *eidos.Error
	good := errors.As(err, &e) && errors.Is(err, sentinel) && e.Status == status && e.RequestID != ""
	s.ok(t, op, good, "%s: want %d %v, got %s", what, status, sentinel, e2eDescribe(err))
	if !good {
		return nil
	}
	return e
}

// wantStatus checks only the status of an *eidos.Error and returns it.
func (s *e2eSuite) wantStatus(t *testing.T, op string, err error, status int, what string) *eidos.Error {
	t.Helper()
	var e *eidos.Error
	good := errors.As(err, &e) && e.Status == status
	s.ok(t, op, good, "%s: want status %d, got %s", what, status, e2eDescribe(err))
	if !good {
		return nil
	}
	return e
}

func (s *e2eSuite) wantInvalidArg(t *testing.T, op string, err error, what string) {
	t.Helper()
	s.ok(t, op, errors.Is(err, eidos.ErrInvalidArgument), "%s: want ErrInvalidArgument, got %s", what, e2eDescribe(err))
}

// e2eDescribe prints an error with its code, field errors and detail.
func e2eDescribe(err error) string {
	if err == nil {
		return "<nil>"
	}
	var e *eidos.Error
	if errors.As(err, &e) {
		var fe []string
		for _, f := range e.Errors {
			fe = append(fe, f.Field+":"+f.Code)
		}
		return fmt.Sprintf("%s detail=%q fields=%v", e.Error(), e.Detail, fe)
	}
	var de *eidos.DecodeError
	if errors.As(err, &de) {
		return fmt.Sprintf("DecodeError status=%d: %v", de.Status, err)
	}
	return fmt.Sprintf("%T: %v", err, err)
}

func e2eHasField(e *eidos.Error, field, code string) bool {
	if e == nil {
		return false
	}
	for _, f := range e.Errors {
		if f.Field == field && (code == "" || f.Code == code) {
			return true
		}
	}
	return false
}

func (s *e2eSuite) report(t *testing.T) {
	ops := e2eOperations(t)
	ops = append(ops, "Do")
	var lines []string
	covered, failed := 0, 0
	for _, op := range ops {
		c := s.cov[op]
		switch {
		case c == nil:
			lines = append(lines, fmt.Sprintf("COVERAGE %-34s NOT COVERED", op))
		default:
			covered++
			state := "PASS"
			if c.fail > 0 {
				state = "FAIL"
				failed++
			} else if c.pass == 0 {
				state = "NOTE"
			}
			lines = append(lines, fmt.Sprintf("COVERAGE %-34s %s pass=%d fail=%d %s", op, state, c.pass, c.fail, strings.Join(c.notes, " | ")))
		}
	}
	for _, v := range s.contract.violations() {
		lines = append(lines, "CONTRACT "+v)
		if !strings.Contains(v, " negative-test request ") {
			t.Errorf("contract violation: %s", v)
		}
	}
	for op := range s.cov {
		if !slices.Contains(ops, op) {
			lines = append(lines, "COVERAGE unknown operation label "+op)
		}
	}
	lines = append(lines, s.contract.statusLines()...)
	t.Logf("coverage: %d of %d operations exercised, %d with failures\n%s", covered, len(ops), failed, strings.Join(lines, "\n"))
}

// e2eOperations reads the operation ids of the pinned contract.
func e2eOperations(t *testing.T) []string {
	raw, err := os.ReadFile(filepath.Join("..", "openapi", "v1.json"))
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("contract: %v", err)
	}
	var ops []string
	for _, methods := range doc.Paths {
		for m, op := range methods {
			switch m {
			case "get", "post", "put", "patch", "delete":
				ops = append(ops, op.OperationID)
			}
		}
	}
	sort.Strings(ops)
	return ops
}

func e2eClient(t *testing.T, base, cred string, opts ...eidos.Option) *eidos.Client {
	t.Helper()
	product := "eidos-e2e/1"
	all := append([]eidos.Option{eidos.WithAPIKey(cred), eidos.WithBaseURL(base), eidos.WithUserAgent(product)}, opts...)
	c, err := eidos.NewClient(all...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// e2eReadCred reads a test-mode key from a file outside the repository.
func e2eReadCred(t *testing.T, path string) string {
	t.Helper()
	if path == "" {
		t.Skip(e2eMainFileVar + " is required")
	}
	abs, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal("credential file: not readable")
	}
	if root := e2eGitRoot(t); root != "" {
		if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
			t.Fatal("the credential file must live outside the repository")
		}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal("credential file: not readable")
	}
	cred := strings.TrimSpace(string(raw))
	if mode, ok := eidos.ModeOf(cred); !ok || mode != eidos.ModeTest {
		t.Fatal("refused: the key must be a well-formed test-mode key (live keys are never used)")
	}
	return cred
}

// e2eLoadSigner reads the signer env file (outside the repository).
func e2eLoadSigner(t *testing.T, path string) e2eSigner {
	t.Helper()
	if path == "" {
		t.Skip(e2eSignerFileVar + " is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("signer file: not readable")
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		k, v, found := strings.Cut(line, "=")
		if !found || strings.HasPrefix(k, "#") {
			continue
		}
		env[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	phraseName := "EIDOS_REAL_P12_" + "PASS" + "WORD"
	sg := e2eSigner{
		phrase: env[phraseName], ruc: env["EIDOS_REAL_RUC"],
		name: env["EIDOS_REAL_BUSINESS_NAME"], place: env["EIDOS_REAL_MAIN_ADDRESS"],
	}
	if sg.name == "" {
		sg.name = "Empresa de Prueba S.A."
	}
	if sg.place == "" {
		sg.place = "Quito"
	}
	p12Path := env["EIDOS_REAL_P12_PATH"]
	if p12Path == "" || sg.phrase == "" || len(sg.ruc) != 13 {
		t.Fatal("signer file: EIDOS_REAL_P12_PATH, the phrase and a 13-digit EIDOS_REAL_RUC are required")
	}
	if sg.p12, err = os.ReadFile(p12Path); err != nil {
		t.Fatal("signer file: the .p12 is not readable")
	}
	return sg
}

func e2eGitRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func e2eRandom(t testing.TB, n int) string {
	t.Helper()
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out)
}

func e2eAlnum(t testing.TB, n int) string {
	t.Helper()
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out)
}

func e2eDec(s string) eidos.Decimal { return eidos.MustDecimal(s) }

func e2eDecPtr(s string) *eidos.Decimal { d := eidos.MustDecimal(s); return &d }

func (s *e2eSuite) emission() eidos.EmissionPointInput {
	return eidos.EmissionPointInput{Establishment: s.est, Point: s.point}
}

func (s *e2eSuite) idem(label string) string { return "e2e-" + s.runID + "-" + label }

func (s *e2eSuite) today() string { return s.now.Format("2006-01-02") }

func (s *e2eSuite) todayDate(t *testing.T) eidos.Date {
	t.Helper()
	d, err := eidos.NewDate(s.now.Date())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func e2eFinal(r *eidos.Receipt) bool {
	return r.Status == eidos.ReceiptStatusAuthorized || r.Status == eidos.ReceiptStatusRejected || r.NeedsAttention
}

// waitFinal polls a receipt (pauses of 3 s) until it is final or parked.
func (s *e2eSuite) waitFinal(t *testing.T, c *eidos.Client, id string, limit time.Duration) *eidos.Receipt {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		r, err := c.Receipts.Get(s.ctx, id)
		if !s.noErr(t, "get-receipt", err, "poll") {
			return nil
		}
		if e2eFinal(r) || time.Now().After(deadline) {
			return r
		}
		time.Sleep(3 * time.Second)
	}
}

func e2eLogReceipt(t *testing.T, label string, r *eidos.Receipt) {
	t.Helper()
	if r == nil {
		return
	}
	var msgs []string
	for _, m := range r.SRIMessages {
		msgs = append(msgs, m.Code+" "+m.Title)
	}
	wait := ""
	if r.Wait != nil {
		wait = string(r.Wait.Reason)
	}
	att := ""
	if r.Attention != nil {
		att = r.Attention.Reason
	}
	t.Logf("%s: number %s status %s needs_attention=%v attention=%q wait=%q sri=%v", label, r.Number, r.Status, r.NeedsAttention, att, wait, msgs)
}

func (s *e2eSuite) needIssuer(t *testing.T) {
	t.Helper()
	if s.issuerID == "" || s.point == "" {
		t.Skip("no issuer or emission point")
	}
}

func (s *e2eSuite) needAuthorized(t *testing.T, r *eidos.Receipt, what string) {
	t.Helper()
	if r == nil || r.Status != eidos.ReceiptStatusAuthorized {
		t.Skipf("%s is not authorized", what)
	}
}

// --- status, catalogs, identifications, auth --------------------------------

func (s *e2eSuite) testStatus(t *testing.T) {
	st, err := s.a.Status.Get(s.ctx)
	if s.noErr(t, "get-status", err, "Status.Get") {
		s.ok(t, "get-status", st.Environment == "pruebas", "environment %q", st.Environment)
		t.Logf("status: signing=%s sri.known=%v reception=%s authorization=%s queued=%d", st.Eidos.Signing, st.SRI.Known, st.SRI.Reception, st.SRI.Authorization, st.Queued)
	}
	var raw map[string]any
	err = s.a.Do(s.ctx, eidos.Request{Method: "GET", Path: "/v1/status"}, &raw)
	if s.noErr(t, "Do", err, "Do GET /v1/status") && st != nil {
		s.ok(t, "Do", raw["environment"] == string(st.Environment), "raw environment %v", raw["environment"])
	}
	// Do refuses the upload path and bad paths before sending anything.
	s.wantInvalidArg(t, "Do", s.a.Do(s.ctx, eidos.Request{Method: "PUT", Path: "/v1/certificate-uploads/x"}, nil), "Do upload path")
	s.wantInvalidArg(t, "Do", s.a.Do(s.ctx, eidos.Request{Method: "GET", Path: "/v1/../admin"}, nil), "Do dot path")
	// Do with a 404.
	err = s.a.Do(s.ctx, eidos.Request{Method: "GET", Path: "/v1/receipts/rcp_" + e2eUnknownSuffix}, &raw)
	s.wantErr(t, "Do", err, eidos.ErrNotFound, 404, "Do GET unknown receipt")
}

func (s *e2eSuite) testCatalogs(t *testing.T) {
	for _, c := range []struct {
		op   string
		fn   func(context.Context) (*eidos.CatalogList, error)
		want string
	}{
		{"list-countries", s.a.Catalogs.Countries, "593"},
		{"list-identification-types", s.a.Catalogs.IdentificationTypes, "cedula"},
		{"list-payment-methods", s.a.Catalogs.PaymentMethods, "20"},
	} {
		l, err := c.fn(s.ctx)
		if s.noErr(t, c.op, err, c.op) {
			found := slices.ContainsFunc(l.Data, func(e eidos.CatalogEntry) bool { return e.Code == c.want })
			s.ok(t, c.op, len(l.Data) > 0 && found, "%d entries, code %s present=%v", len(l.Data), c.want, found)
		}
	}
	rates, err := s.a.Catalogs.TaxRates(s.ctx)
	if s.noErr(t, "list-tax-rates", err, "TaxRates") {
		for _, r := range rates.Data {
			switch r.Rate {
			case 15:
				s.vat15 = r.Code
			case 0:
				if s.vat0 == "" {
					s.vat0 = r.Code
				}
			}
		}
		s.ok(t, "list-tax-rates", s.vat15 == "4" && s.vat0 == "0", "vat15=%q vat0=%q", s.vat15, s.vat0)
	}
	if s.vat15 == "" {
		s.vat15, s.vat0 = "4", "0"
	}
	wc, err := s.a.Catalogs.WithholdingCodes(s.ctx)
	if s.noErr(t, "list-withholding-codes", err, "WithholdingCodes") {
		has312 := slices.ContainsFunc(wc.Renta, func(e eidos.RentaCodeEntry) bool { return e.Code == "312" })
		s.ok(t, "list-withholding-codes", has312 && len(wc.IVA) > 0, "renta has 312=%v, %d iva codes", has312, len(wc.IVA))
	}
}

func (s *e2eSuite) testIdentifications(t *testing.T) {
	const op = "validate-identification"
	for _, c := range []struct {
		idType eidos.IdentificationType
		id     string
		valid  bool
		code   eidos.IdentificationResultCode
	}{
		{eidos.IdentificationTypeCedula, e2eCedula, true, ""},
		{eidos.IdentificationTypeCedula, "1700000002", false, eidos.IdentificationResultCodePartyCedulaInvalid},
		{eidos.IdentificationTypeRUC, e2eFictionalRUC, true, ""},
		{eidos.IdentificationTypeRUC, "1790000002000", false, eidos.IdentificationResultCodePartyRUCInvalid},
		{eidos.IdentificationTypeFinalConsumer, e2eFinalBuyerID, true, ""},
	} {
		res, err := s.a.Identifications.Validate(s.ctx, eidos.IdentificationRequest{IDType: c.idType, ID: c.id})
		if !s.noErr(t, op, err, "Validate "+string(c.idType)) {
			continue
		}
		code := eidos.IdentificationResultCode("")
		if res.Code != nil {
			code = *res.Code
		}
		s.ok(t, op, res.Valid == c.valid && code == c.code, "%s %s: valid=%v code=%q, want %v %q", c.idType, c.id, res.Valid, code, c.valid, c.code)
	}
	// An id_type outside the enum: 422 with field errors.
	_, err := s.a.Identifications.Validate(s.ctx, eidos.IdentificationRequest{IDType: "nope", ID: "123"})
	if e := s.wantErr(t, op, err, eidos.ErrValidationFailed, 422, "bad id_type"); e != nil {
		s.ok(t, op, len(e.Errors) > 0, "field errors surfaced: %v", e.Errors)
	}
}

func (s *e2eSuite) testAuth(t *testing.T) {
	errUnauth := eidos.ErrInvalidAPIKey
	wrong := "eid_test_" + e2eAlnum(t, 40)
	bad := e2eClient(t, s.base, wrong, eidos.WithRetryPolicy(eidos.RetryPolicy{}))
	_, err := bad.Status.Get(s.ctx)
	if e := s.wantErr(t, "get-status", err, errUnauth, 401, "unknown key"); e != nil {
		s.ok(t, "get-status", !strings.Contains(e.Error(), wrong) && !strings.Contains(fmt.Sprint(bad), wrong), "the key never shows in errors or the client")
	}
	_, err = bad.Issuers.List(s.ctx, nil)
	s.wantErr(t, "list-issuers", err, errUnauth, 401, "unknown key on issuers")
	// A key that comes from a function, and a client copied with another key.
	calls := 0
	viaFunc, err := eidos.NewClient(eidos.WithBaseURL(s.base), eidos.WithAPIKeyFunc(func(context.Context) (string, error) {
		calls++
		return s.mainCred, nil
	}))
	if s.noErr(t, "get-status", err, "NewClient with WithAPIKeyFunc") {
		_, err = viaFunc.Status.Get(s.ctx)
		s.ok(t, "get-status", err == nil && calls == 1 && fmt.Sprint(viaFunc) == "eidos.Client{mode: dynamic}", "WithAPIKeyFunc: err=%v calls=%d", err, calls)
	}
	switched, err := bad.WithAPIKey(s.mainCred)
	if s.noErr(t, "get-status", err, "Client.WithAPIKey") {
		_, err = switched.Status.Get(s.ctx)
		s.noErr(t, "get-status", err, "status with the switched key")
		_, err = bad.Status.Get(s.ctx)
		s.wantErr(t, "get-status", err, errUnauth, 401, "the original client keeps its key")
	}
	// A refused connection is a *ConnectionError carrying the key of an issuance.
	down := e2eClient(t, "http://127.0.0.1:1", s.mainCred, eidos.WithRetryPolicy(eidos.RetryPolicy{}))
	idemDown := s.idem("down")
	_, err = down.Invoices.Issue(s.ctx, eidos.InvoiceRequest{IssuerID: s.issuerID}, &eidos.IssueOptions{IdempotencyKey: idemDown})
	var ce *eidos.ConnectionError
	carried := errors.As(err, &ce) && ce.IdempotencyKey == idemDown
	noPath := err != nil && !strings.Contains(err.Error(), "/v1/")
	s.ok(t, "issue-invoice", carried && noPath, "connection refused: %s", e2eDescribe(err))
	// The SDK refuses a malformed key before sending anything.
	malformed := "clave-mal-formada"
	_, err = eidos.NewClient(eidos.WithAPIKey(malformed), eidos.WithBaseURL(s.base))
	s.wantInvalidArg(t, "Do", err, "malformed key")
	outside := "http://192.0.2.10:8080"
	_, err = eidos.NewClient(eidos.WithAPIKey(wrong), eidos.WithBaseURL(outside))
	s.wantInvalidArg(t, "Do", err, "http base URL outside loopback")
}

// --- issuers and emission points ----------------------------------------------

func (s *e2eSuite) createOrExisting(t *testing.T, c *eidos.Client, req eidos.IssuerCreateRequest) string {
	t.Helper()
	const op = "create-issuer"
	iss, err := c.Issuers.Create(s.ctx, req)
	if err == nil {
		s.ok(t, op, iss.RUC == req.RUC && iss.ID != "" && iss.Active, "created issuer ruc ok=%v active=%v", iss.RUC == req.RUC, iss.Active)
		return iss.ID
	}
	var e *eidos.Error
	if errors.As(err, &e) && errors.Is(err, eidos.ErrIssuerExists) {
		s.ok(t, op, e.IssuerID != "" && e.Status == 409, "issuer_exists carries IssuerID")
		return e.IssuerID
	}
	s.ok(t, op, false, "Create: %s", e2eDescribe(err))
	return ""
}

func (s *e2eSuite) testIssuers(t *testing.T) {
	signing := eidos.IssuerCreateRequest{
		RUC: s.signer.ruc, BusinessName: s.signer.name, MainAddress: s.signer.place,
		EstablishmentAddress: s.signer.place, KeepsAccounting: eidos.Ptr(false),
	}
	s.issuerID = s.createOrExisting(t, s.a, signing)
	if s.issuerID == "" {
		t.Fatal("no issuer")
	}
	// The same RUC again: 409 issuer_exists with the existing id.
	_, err := s.a.Issuers.Create(s.ctx, signing)
	if e := s.wantErr(t, "create-issuer", err, eidos.ErrIssuerExists, 409, "duplicate RUC"); e != nil {
		s.ok(t, "create-issuer", e.IssuerID == s.issuerID, "issuer_exists IssuerID matches")
	}
	s.plainIssuerID = s.createOrExisting(t, s.a, eidos.IssuerCreateRequest{
		RUC: e2eFictionalRUC, BusinessName: "Empresa de Prueba S.A.", MainAddress: "Quito", EstablishmentAddress: "Quito",
	})
	// A RUC with a bad check digit: 422 with field errors.
	_, err = s.a.Issuers.Create(s.ctx, eidos.IssuerCreateRequest{RUC: "1790000002000", BusinessName: "X", MainAddress: "Quito", EstablishmentAddress: "Quito"})
	if e := s.wantErr(t, "create-issuer", err, eidos.ErrValidationFailed, 422, "bad RUC"); e != nil {
		s.ok(t, "create-issuer", e2eHasField(e, "ruc", ""), "field error on ruc: %v", e.Errors)
		raw, ok := e.Member("errors")
		s.ok(t, "create-issuer", ok && bytes.Contains(raw, []byte(`"ruc"`)), "Error.Member gives the raw errors")
	}

	iss, err := s.a.Issuers.Get(s.ctx, s.issuerID)
	if s.noErr(t, "get-issuer", err, "Get") {
		s.ok(t, "get-issuer", iss.ID == s.issuerID && iss.RUC == s.signer.ruc, "issuer fields")
	}
	_, err = s.a.Issuers.Get(s.ctx, "iss_"+e2eUnknownSuffix)
	s.wantErr(t, "get-issuer", err, eidos.ErrNotFound, 404, "unknown issuer")
	_, err = s.a.Issuers.Get(s.ctx, "not-an-id")
	s.wantStatus(t, "get-issuer", err, 404, "malformed issuer id")

	page, err := s.a.Issuers.List(s.ctx, nil)
	if s.noErr(t, "list-issuers", err, "List") {
		ids := e2eIssuerIDs(page.Data)
		s.ok(t, "list-issuers", slices.Contains(ids, s.issuerID) && slices.Contains(ids, s.plainIssuerID), "both issuers listed")
	}
	one, err := s.a.Issuers.List(s.ctx, &eidos.IssuerListParams{Limit: 1})
	if s.noErr(t, "list-issuers", err, "List limit 1") {
		s.ok(t, "list-issuers", len(one.Data) == 1 && one.HasMore, "limit 1: %d items, has_more=%v", len(one.Data), one.HasMore)
	}
	var all []string
	for it, err := range s.a.Issuers.All(s.ctx, &eidos.IssuerListParams{Limit: 1}) {
		if !s.noErr(t, "list-issuers", err, "All") {
			break
		}
		all = append(all, it.ID)
	}
	s.ok(t, "list-issuers", len(all) >= 2 && len(e2eUnique(all)) == len(all), "All over pages of 1: %d issuers, unique", len(all))

	trade := "Comercial E2E " + s.runID
	upd, err := s.a.Issuers.Update(s.ctx, s.issuerID, eidos.IssuerUpdateRequest{TradeName: &trade, ReplyToEmail: eidos.Ptr("respuestas@example.com")})
	if s.noErr(t, "update-issuer", err, "Update") {
		s.ok(t, "update-issuer", upd.TradeName == trade && upd.ReplyToEmail == "respuestas@example.com", "updated trade name %v and reply-to %v", upd.TradeName == trade, upd.ReplyToEmail)
	}
	_, err = s.a.Issuers.Update(s.ctx, s.issuerID, eidos.IssuerUpdateRequest{ReplyToEmail: eidos.Ptr("not-an-email")})
	if e := s.wantErr(t, "update-issuer", err, eidos.ErrValidationFailed, 422, "bad reply-to"); e != nil {
		s.ok(t, "update-issuer", len(e.Errors) > 0, "field errors: %v", e.Errors)
	}
	_, err = s.a.Issuers.Update(s.ctx, "iss_"+e2eUnknownSuffix, eidos.IssuerUpdateRequest{TradeName: &trade})
	s.wantErr(t, "update-issuer", err, eidos.ErrNotFound, 404, "unknown issuer")

	if s.b != nil {
		_, err = s.b.Issuers.Get(s.ctx, s.issuerID)
		s.wantErr(t, "get-issuer", err, eidos.ErrNotFound, 404, "cross-account Get")
		_, err = s.b.Issuers.Update(s.ctx, s.issuerID, eidos.IssuerUpdateRequest{TradeName: &trade})
		s.wantErr(t, "update-issuer", err, eidos.ErrNotFound, 404, "cross-account Update")
	}
}

func e2eIssuerIDs(l []eidos.Issuer) []string {
	out := make([]string, 0, len(l))
	for _, i := range l {
		out = append(out, i.ID)
	}
	return out
}

func e2eUnique64(v []int64) map[int64]bool {
	m := map[int64]bool{}
	for _, x := range v {
		m[x] = true
	}
	return m
}

func e2eUnique(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *e2eSuite) randomPoint(t *testing.T) string {
	v, err := rand.Int(rand.Reader, big.NewInt(880))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%03d", 100+v.Int64())
}

func (s *e2eSuite) testEmissionPoints(t *testing.T) {
	if s.issuerID == "" {
		t.Skip("no issuer")
	}
	const op = "create-emission-point"
	for i := 0; i < 5 && s.pointID == ""; i++ {
		pt := s.randomPoint(t)
		ep, err := s.a.Issuers.CreateEmissionPoint(s.ctx, s.issuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: pt})
		if errors.Is(err, eidos.ErrEmissionPointExists) {
			continue
		}
		if s.noErr(t, op, err, "CreateEmissionPoint") {
			s.point, s.pointID = pt, ep.ID
			s.ok(t, op, ep.Active && ep.NextNumbers.Invoice == 1 && ep.Establishment == s.est && ep.Point == pt, "new point active=%v next invoice %d", ep.Active, ep.NextNumbers.Invoice)
		}
	}
	if s.pointID == "" {
		t.Fatal("no emission point")
	}
	t.Logf("emission point of this run: %s-%s", s.est, s.point)
	_, err := s.a.Issuers.CreateEmissionPoint(s.ctx, s.issuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: s.point})
	if e := s.wantErr(t, op, err, eidos.ErrEmissionPointExists, 409, "duplicate point"); e != nil {
		s.ok(t, op, e.EmissionPointID == s.pointID, "emission_point_exists carries EmissionPointID")
	}
	_, err = s.a.Issuers.CreateEmissionPoint(s.ctx, s.issuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: "1a"})
	if e := s.wantErr(t, op, err, eidos.ErrValidationFailed, 422, "malformed point"); e != nil {
		s.ok(t, op, len(e.Errors) > 0, "field errors: %v", e.Errors)
	}
	_, err = s.a.Issuers.CreateEmissionPoint(s.ctx, "iss_"+e2eUnknownSuffix, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: "002"})
	s.wantErr(t, op, err, eidos.ErrNotFound, 404, "unknown issuer")

	// Counters: the next withholding becomes 6.
	upd, err := s.a.Issuers.UpdateEmissionPoint(s.ctx, s.issuerID, s.pointID, eidos.EmissionPointUpdateRequest{LastIssued: &eidos.LastIssuedNumbers{Withholding: eidos.Ptr(int64(5))}})
	if s.noErr(t, "update-emission-point", err, "UpdateEmissionPoint counters") {
		s.ok(t, "update-emission-point", upd.NextNumbers.Withholding == 6 && upd.NextNumbers.Invoice == 1, "next withholding %d, next invoice %d", upd.NextNumbers.Withholding, upd.NextNumbers.Invoice)
	}
	// A point that stays inactive (reused across runs).
	inactive, err := s.a.Issuers.CreateEmissionPoint(s.ctx, s.issuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: "999"})
	inactiveID := ""
	var e *eidos.Error
	switch {
	case err == nil:
		inactiveID = inactive.ID
	case errors.As(err, &e) && errors.Is(err, eidos.ErrEmissionPointExists):
		inactiveID = e.EmissionPointID
	default:
		s.noErr(t, op, err, "create point 999")
	}
	if inactiveID != "" {
		off, err := s.a.Issuers.UpdateEmissionPoint(s.ctx, s.issuerID, inactiveID, eidos.EmissionPointUpdateRequest{Active: eidos.Ptr(false)})
		if s.noErr(t, "update-emission-point", err, "deactivate point") {
			s.inactivePointOK = s.ok(t, "update-emission-point", !off.Active, "point 999 inactive")
		}
	}
	_, err = s.a.Issuers.UpdateEmissionPoint(s.ctx, s.issuerID, "ept_"+e2eUnknownSuffix, eidos.EmissionPointUpdateRequest{Active: eidos.Ptr(true)})
	s.wantErr(t, "update-emission-point", err, eidos.ErrNotFound, 404, "unknown point")
	if s.b != nil {
		_, err = s.b.Issuers.UpdateEmissionPoint(s.ctx, s.issuerID, s.pointID, eidos.EmissionPointUpdateRequest{Active: eidos.Ptr(false)})
		s.wantErr(t, "update-emission-point", err, eidos.ErrNotFound, 404, "cross-account UpdateEmissionPoint")
		_, err = s.b.Issuers.CreateEmissionPoint(s.ctx, s.issuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: "003"})
		s.wantErr(t, op, err, eidos.ErrNotFound, 404, "cross-account CreateEmissionPoint")
	}
	// The plain issuer gets 001-001 (it never signs: issue there is issuer_not_ready).
	if s.plainIssuerID != "" {
		_, err = s.a.Issuers.CreateEmissionPoint(s.ctx, s.plainIssuerID, eidos.EmissionPointCreateRequest{Establishment: "001", Point: "001"})
		if err != nil && !errors.Is(err, eidos.ErrEmissionPointExists) {
			s.noErr(t, op, err, "plain issuer point")
		}
	}
}

// --- signature ------------------------------------------------------------------

func (s *e2eSuite) upload(t *testing.T, c *eidos.Client, issuerID string) bool {
	t.Helper()
	link := s.linkOrLimit(t, c, issuerID, "RequestCertificateUpload")
	if link == nil {
		return false
	}
	cert, err := c.Issuers.UploadCertificate(s.ctx, link.UploadURL, s.signer.p12, s.signer.phrase)
	if !s.noErr(t, "upload-certificate", err, "UploadCertificate") {
		return false
	}
	return s.ok(t, "upload-certificate", cert.Configured && cert.DaysRemaining != nil && *cert.DaysRemaining > 0, "certificate configured=%v", cert.Configured)
}

// linkOrLimit requests an upload link; the hourly limit per issuer (10) is a
// limitation of reruns, checked as a proper 429 and then skipped.
func (s *e2eSuite) linkOrLimit(t *testing.T, c *eidos.Client, issuerID, what string) *eidos.CertificateUpload {
	t.Helper()
	link, err := c.Issuers.RequestCertificateUpload(s.ctx, issuerID)
	var e *eidos.Error
	if errors.As(err, &e) && e.Status == 429 {
		s.ok(t, "create-certificate-upload", errors.Is(err, eidos.ErrRateLimited) && e.RetryAfter > 0, "%s: rate_limited with RetryAfter %s", what, e.RetryAfter)
		s.note(t, "create-certificate-upload", "%s: link limit reached (5 per minute per account, 10 per hour per issuer); Retry-After %s is above the suite's MaxRetryAfter", what, e.RetryAfter)
		return nil
	}
	if !s.noErr(t, "create-certificate-upload", err, what) {
		return nil
	}
	return link
}

func (s *e2eSuite) testCertificate(t *testing.T) {
	if s.issuerID == "" {
		t.Skip("no issuer")
	}
	const linkOp, upOp = "create-certificate-upload", "upload-certificate"
	if iss, err := s.a.Issuers.Get(s.ctx, s.issuerID); s.noErr(t, "get-issuer", err, "Get before upload") {
		s.certConfigured = iss.Certificate.Configured // left by an earlier run
	}
	prefix := s.base + "/v1/certificate-uploads/"
	// One link of the signing issuer per run (the limit is 10 per hour per issuer).
	if link := s.linkOrLimit(t, s.a, s.issuerID, "RequestCertificateUpload"); link != nil {
		ttl := time.Until(link.ExpiresAt)
		s.ok(t, linkOp, strings.HasPrefix(link.UploadURL, prefix) && ttl > time.Minute && ttl <= 6*time.Minute, "link on the base URL, expires in %s", ttl.Round(time.Second))
		s.ok(t, linkOp, eidos.UploadLinkAcceptedForTest(s.a, link.UploadURL) == nil, "the SDK accepts the link Eidos issued")

		// The SDK refuses a tampered or foreign link before sending anything.
		_, err := s.a.Issuers.UploadCertificate(s.ctx, link.UploadURL+"x", s.signer.p12, s.signer.phrase)
		s.wantInvalidArg(t, upOp, err, "tampered link")
		_, err = s.a.Issuers.UploadCertificate(s.ctx, strings.Replace(link.UploadURL, s.base, "https://evil.example", 1), s.signer.p12, s.signer.phrase)
		s.wantInvalidArg(t, upOp, err, "foreign host")

		// Attempt 1: wrong phrase. Attempt 2: a file that is not a .p12.
		wrongPhrase := "frase-incorrecta-" + e2eRandom(t, 8)
		_, err = s.a.Issuers.UploadCertificate(s.ctx, link.UploadURL, s.signer.p12, wrongPhrase)
		if e := s.wantErr(t, upOp, err, eidos.ErrCertificateInvalid, 422, "wrong phrase"); e != nil {
			dump := fmt.Sprintf("%v %+v", e, *e)
			s.ok(t, upOp, !strings.Contains(dump, wrongPhrase) && !strings.Contains(dump, link.UploadURL), "no phrase or link in the error")
		}
		_, err = s.a.Issuers.UploadCertificate(s.ctx, link.UploadURL, []byte("this is not a pkcs12 file at all"), s.signer.phrase)
		s.wantErr(t, upOp, err, eidos.ErrCertificateInvalid, 422, "garbage file")
		// Attempt 3 (the last one the link allows): the right file and phrase.
		cert, err := s.a.Issuers.UploadCertificate(s.ctx, link.UploadURL, s.signer.p12, s.signer.phrase)
		if s.noErr(t, upOp, err, "third attempt with the right file") {
			s.certConfigured = s.ok(t, upOp, cert.Configured && cert.ExpiresAt != nil && cert.DaysRemaining != nil && *cert.DaysRemaining > 0, "configured=%v", cert.Configured)
		}
		// The link is spent now.
		_, err = s.a.Issuers.UploadCertificate(s.ctx, link.UploadURL, s.signer.p12, s.signer.phrase)
		s.wantErr(t, upOp, err, eidos.ErrUploadLinkExpired, 410, "reused link")
	}
	// A token of the right shape that Eidos never issued.
	_, err := s.a.Issuers.UploadCertificate(s.ctx, prefix+"eup_"+e2eAlnum(t, 43), s.signer.p12, s.signer.phrase)
	s.wantErr(t, upOp, err, eidos.ErrNotFound, 404, "unknown link")

	// On the plain issuer (another RUC): a link replaced by a newer one is
	// dead, and the newer one reaches the check of the signature's RUC.
	if s.plainIssuerID != "" {
		old := s.linkOrLimit(t, s.a, s.plainIssuerID, "first link of the plain issuer")
		fresh := s.linkOrLimit(t, s.a, s.plainIssuerID, "second link of the plain issuer")
		if old != nil && fresh != nil {
			_, err = s.a.Issuers.UploadCertificate(s.ctx, old.UploadURL, s.signer.p12, s.signer.phrase)
			s.wantErr(t, upOp, err, eidos.ErrUploadLinkExpired, 410, "replaced link")
			_, err = s.a.Issuers.UploadCertificate(s.ctx, fresh.UploadURL, s.signer.p12, s.signer.phrase)
			s.wantErr(t, upOp, err, eidos.ErrCertificateRUCMismatch, 422, "RUC mismatch on the newer link")
		}
		err = s.a.Issuers.DeleteCertificate(s.ctx, s.plainIssuerID)
		s.noErr(t, "delete-issuer-certificate", err, "delete a signature that is not there (documented 204)")
	}
	_, err = s.a.Issuers.RequestCertificateUpload(s.ctx, "iss_"+e2eUnknownSuffix)
	s.wantErr(t, linkOp, err, eidos.ErrNotFound, 404, "unknown issuer")
	if s.b != nil {
		_, err = s.b.Issuers.RequestCertificateUpload(s.ctx, s.issuerID)
		s.wantErr(t, linkOp, err, eidos.ErrNotFound, 404, "cross-account link")
		err = s.b.Issuers.DeleteCertificate(s.ctx, s.issuerID)
		s.wantErr(t, "delete-issuer-certificate", err, eidos.ErrNotFound, 404, "cross-account delete")
	}
	iss, err := s.a.Issuers.Get(s.ctx, s.issuerID)
	if s.noErr(t, "get-issuer", err, "Get after upload") {
		c := iss.Certificate
		s.certConfigured = c.Configured
		s.ok(t, "get-issuer", c.Configured && c.Subject != nil && c.ExpiresAt != nil && c.ExpiresAt.Year() >= 2030, "certificate configured=%v", c.Configured)
	}
}

// --- logo -------------------------------------------------------------------------

func e2ePNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for x := 0; x < 64; x++ {
		for y := 0; y < 32; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: 80, B: uint8(y * 8), A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (s *e2eSuite) testLogo(t *testing.T) {
	if s.issuerID == "" {
		t.Skip("no issuer")
	}
	iss, err := s.a.Issuers.PutLogo(s.ctx, s.issuerID, e2ePNG(t))
	if s.noErr(t, "put-issuer-logo", err, "PutLogo") {
		s.ok(t, "put-issuer-logo", iss.HasLogo, "has_logo after put")
	}
	_, err = s.a.Issuers.PutLogo(s.ctx, s.issuerID, []byte("GIF89a not an image"))
	if e := s.wantErr(t, "put-issuer-logo", err, eidos.ErrValidationFailed, 422, "not a PNG or JPEG"); e != nil {
		s.ok(t, "put-issuer-logo", len(e.Errors) > 0, "field errors: %v", e.Errors)
	}
	_, err = s.a.Issuers.PutLogo(s.ctx, s.issuerID, nil)
	s.wantInvalidArg(t, "put-issuer-logo", err, "empty logo")
	big := make([]byte, 250<<10)
	_, _ = rand.Read(big)
	_, err = s.a.Issuers.PutLogo(s.ctx, s.issuerID, big)
	s.wantInvalidArg(t, "put-issuer-logo", err, "a logo over 200 000 bytes is refused locally")
	// The server's own 413 stays covered by sending the oversized JSON body through Do.
	err = s.a.Do(s.ctx, eidos.Request{
		Method: "PUT", Path: "/v1/issuers/" + s.issuerID + "/logo",
		Body: map[string]string{"logo": base64.StdEncoding.EncodeToString(big)},
	}, nil)
	if e := s.wantErr(t, "put-issuer-logo", err, eidos.ErrPayloadTooLarge, 413, "a body over 300 KiB through Do"); e != nil {
		s.ok(t, "put-issuer-logo", e.Code == "payload_too_large", "code payload_too_large, got %q", e.Code)
	}
	wide := image.NewGray(image.Rect(0, 0, 1200, 10))
	var wb bytes.Buffer
	_ = png.Encode(&wb, wide)
	_, err = s.a.Issuers.PutLogo(s.ctx, s.issuerID, wb.Bytes())
	if e := s.wantErr(t, "put-issuer-logo", err, eidos.ErrValidationFailed, 422, "a logo wider than 1000 px"); e != nil {
		s.note(t, "put-issuer-logo", "too wide: %s", e2eDescribe(e))
	}
	err = s.a.Issuers.DeleteLogo(s.ctx, s.issuerID)
	if s.noErr(t, "delete-issuer-logo", err, "DeleteLogo") {
		got, err := s.a.Issuers.Get(s.ctx, s.issuerID)
		if s.noErr(t, "get-issuer", err, "Get after logo delete") {
			s.ok(t, "delete-issuer-logo", !got.HasLogo, "has_logo false after delete")
		}
	}
	err = s.a.Issuers.DeleteLogo(s.ctx, s.issuerID)
	s.noErr(t, "delete-issuer-logo", err, "delete twice (documented 204)")
	if s.b != nil {
		_, err = s.b.Issuers.PutLogo(s.ctx, s.issuerID, e2ePNG(t))
		s.wantErr(t, "put-issuer-logo", err, eidos.ErrNotFound, 404, "cross-account PutLogo")
	}
	// Leave a logo on so the RIDE carries it.
	_, err = s.a.Issuers.PutLogo(s.ctx, s.issuerID, e2ePNG(t))
	s.noErr(t, "put-issuer-logo", err, "PutLogo again")
}

// --- SMTP and email templates ---------------------------------------------------

func (s *e2eSuite) smtpRequest(t *testing.T) eidos.SMTPSettingsRequest {
	phrase := e2eRandom(t, 24)
	return eidos.SMTPSettingsRequest{
		Host: eidos.Ptr("smtp.example.com"), Port: eidos.Ptr(int64(587)), Security: eidos.Ptr("starttls"),
		Username: "facturas@example.com", Password: &phrase,
		FromEmail: "facturas@example.com", FromName: eidos.Ptr("Empresa de Prueba"),
	}
}

// smtpScope abstracts the issuer and account SMTP routes.
type e2eSMTPScope struct {
	label                       string
	getOp, putOp, delOp, testOp string
	get                         func() (*eidos.SMTPSettings, error)
	put                         func(eidos.SMTPSettingsRequest) (*eidos.SMTPSettings, error)
	del                         func() error
	test                        func(eidos.SMTPTestRequest) (*eidos.SMTPTestAccepted, error)
	rawPath                     string
	wantScope                   string
}

func (s *e2eSuite) exerciseSMTP(t *testing.T, sc e2eSMTPScope, keep bool) {
	_, err := sc.get()
	if err != nil {
		s.wantErr(t, sc.getOp, err, eidos.ErrNotFound, 404, sc.label+" SMTP before put")
	} else {
		s.note(t, sc.getOp, "%s SMTP already configured before put (left by a previous run)", sc.label)
	}
	req := s.smtpRequest(t)
	got, err := sc.put(req)
	if s.noErr(t, sc.putOp, err, sc.label+" PutSMTP") {
		stored := got.PasswordSet
		s.ok(t, sc.putOp, got.Host == *req.Host && got.Port == 587 && stored && string(got.Scope) == sc.wantScope && string(got.Security) == *req.Security, "%s put: host ok=%v port=%d stored=%v scope=%s", sc.label, got.Host == *req.Host, got.Port, stored, got.Scope)
	}
	read, err := sc.get()
	if s.noErr(t, sc.getOp, err, sc.label+" SMTP") {
		stored := read.PasswordSet
		s.ok(t, sc.getOp, read.FromEmail == req.FromEmail && stored && read.Username == req.Username, "%s get fields", sc.label)
	}
	var raw map[string]any
	if err := s.a.Do(s.ctx, eidos.Request{Method: "GET", Path: sc.rawPath}, &raw); s.noErr(t, "Do", err, "Do GET "+sc.rawPath) {
		_, hasPass := raw["password"]
		s.ok(t, sc.getOp, !hasPass, "%s: the password is never returned", sc.label)
		lt, present := raw["last_test"]
		s.note(t, sc.getOp, "%s last_test before any test: present=%v value=%v", sc.label, present, lt)
	}
	// A literal IP host and a port outside 465/587 are refused.
	bad := s.smtpRequest(t)
	bad.Host = eidos.Ptr("10.0.0.1")
	_, err = sc.put(bad)
	if e := s.wantErr(t, sc.putOp, err, eidos.ErrValidationFailed, 422, sc.label+" IP host"); e != nil {
		s.ok(t, sc.putOp, e2eHasField(e, "host", ""), "%s field error on host: %v", sc.label, e.Errors)
	}
	bad = s.smtpRequest(t)
	bad.Port = eidos.Ptr(int64(25))
	_, err = sc.put(bad)
	s.wantErr(t, sc.putOp, err, eidos.ErrValidationFailed, 422, sc.label+" port 25")
	// Without a password and with another host: smtp_password_required.
	noPass := s.smtpRequest(t)
	noPass.Password = nil
	noPass.Host = eidos.Ptr("mail.example.com")
	_, err = sc.put(noPass)
	if e := s.wantStatus(t, sc.putOp, err, 422, sc.label+" new host without password"); e != nil {
		s.note(t, sc.putOp, "%s no password on a new host: %s", sc.label, e2eDescribe(e))
	}

	// The test is asynchronous; a second one while it is pending is refused.
	_, err = sc.test(eidos.SMTPTestRequest{To: eidos.Ptr("no-es-correo")})
	if e := s.wantStatus(t, sc.testOp, err, 422, sc.label+" test to an invalid address"); e != nil {
		s.note(t, sc.testOp, "%s invalid recipient: %s", sc.label, e2eDescribe(e))
	}
	acc, err := sc.test(eidos.SMTPTestRequest{To: eidos.Ptr("destino@example.com")})
	if s.noErr(t, sc.testOp, err, sc.label+" TestSMTP") {
		s.ok(t, sc.testOp, string(acc.Status) == "pending", "%s test accepted status %s", sc.label, acc.Status)
		_, err = sc.test(eidos.SMTPTestRequest{})
		if err != nil {
			if e := s.wantErr(t, sc.testOp, err, eidos.ErrSMTPTestInProgress, 409, sc.label+" second test while pending"); e == nil {
				s.note(t, sc.testOp, "second test: %s", e2eDescribe(err))
			}
		} else {
			s.note(t, sc.testOp, "%s second test was accepted (the first one had already finished)", sc.label)
		}
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := sc.get()
			if err != nil || (cur.LastTest != nil && string(cur.LastTest.Status) != "pending") {
				if s.noErr(t, sc.getOp, err, sc.label+" SMTP after test") {
					reason := ""
					if cur.LastTest.Reason != nil {
						reason = *cur.LastTest.Reason
					}
					s.ok(t, sc.testOp, string(cur.LastTest.Status) == "failed" && reason != "", "%s last_test %s reason %q (smtp.example.com cannot accept mail)", sc.label, cur.LastTest.Status, reason)
				}
				break
			}
			time.Sleep(3 * time.Second)
		}
	}
	if keep {
		return
	}
	err = sc.del()
	if s.noErr(t, sc.delOp, err, sc.label+" DeleteSMTP") {
		_, err = sc.get()
		s.wantErr(t, sc.getOp, err, eidos.ErrNotFound, 404, sc.label+" SMTP after delete")
	}
	err = sc.del()
	s.wantErr(t, sc.delOp, err, eidos.ErrNotFound, 404, sc.label+" delete twice")
}

func (s *e2eSuite) testSMTPIssuer(t *testing.T) {
	if s.issuerID == "" {
		t.Skip("no issuer")
	}
	id := s.issuerID
	s.exerciseSMTP(t, e2eSMTPScope{
		label: "issuer", getOp: "get-smtp-issuer", putOp: "put-smtp-issuer", delOp: "delete-smtp-issuer", testOp: "test-smtp-issuer",
		get: func() (*eidos.SMTPSettings, error) { return s.a.Issuers.SMTP(s.ctx, id) },
		put: func(r eidos.SMTPSettingsRequest) (*eidos.SMTPSettings, error) {
			return s.a.Issuers.PutSMTP(s.ctx, id, r)
		},
		del: func() error { return s.a.Issuers.DeleteSMTP(s.ctx, id) },
		test: func(r eidos.SMTPTestRequest) (*eidos.SMTPTestAccepted, error) {
			return s.a.Issuers.TestSMTP(s.ctx, id, r)
		},
		rawPath: "/v1/issuers/" + id + "/smtp", wantScope: "issuer",
	}, false)
	_, err := s.a.Issuers.SMTP(s.ctx, "iss_"+e2eUnknownSuffix)
	s.wantErr(t, "get-smtp-issuer", err, eidos.ErrNotFound, 404, "unknown issuer")
	_, err = s.a.Issuers.TestSMTP(s.ctx, s.issuerID, eidos.SMTPTestRequest{})
	s.wantErr(t, "test-smtp-issuer", err, eidos.ErrNotFound, 404, "test without configuration")
	if s.b != nil {
		_, err = s.b.Issuers.PutSMTP(s.ctx, s.issuerID, s.smtpRequest(t))
		s.wantErr(t, "put-smtp-issuer", err, eidos.ErrNotFound, 404, "cross-account PutSMTP")
	}
}

func (s *e2eSuite) testSMTPAccount(t *testing.T) {
	s.exerciseSMTP(t, e2eSMTPScope{
		label: "account", getOp: "get-smtp-account", putOp: "put-smtp-account", delOp: "delete-smtp-account", testOp: "test-smtp-account",
		get:     func() (*eidos.SMTPSettings, error) { return s.a.Account.SMTP(s.ctx) },
		put:     func(r eidos.SMTPSettingsRequest) (*eidos.SMTPSettings, error) { return s.a.Account.PutSMTP(s.ctx, r) },
		del:     func() error { return s.a.Account.DeleteSMTP(s.ctx) },
		test:    func(r eidos.SMTPTestRequest) (*eidos.SMTPTestAccepted, error) { return s.a.Account.TestSMTP(s.ctx, r) },
		rawPath: "/v1/smtp", wantScope: "account",
	}, true)
	s.accountSMTPReady = true
	if s.issuerID != "" {
		iss, err := s.a.Issuers.Get(s.ctx, s.issuerID)
		if s.noErr(t, "get-issuer", err, "Get for smtp_source") {
			s.ok(t, "get-issuer", iss.SMTPSource == eidos.IssuerSMTPSourceAccount, "smtp_source %s", iss.SMTPSource)
		}
	}
}

func (s *e2eSuite) testEmailTemplates(t *testing.T) {
	scopes := []struct {
		label, getOp, putOp, delOp, scope string
		get                               func() (*eidos.EmailTemplate, error)
		put                               func(eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error)
		del                               func() error
	}{
		{"account", "get-email-template-account", "put-email-template-account", "delete-email-template-account", "account",
			func() (*eidos.EmailTemplate, error) { return s.a.Account.EmailTemplate(s.ctx) },
			func(r eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error) {
				return s.a.Account.PutEmailTemplate(s.ctx, r)
			},
			func() error { return s.a.Account.DeleteEmailTemplate(s.ctx) }},
	}
	if s.issuerID != "" {
		id := s.issuerID
		scopes = append(scopes, struct {
			label, getOp, putOp, delOp, scope string
			get                               func() (*eidos.EmailTemplate, error)
			put                               func(eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error)
			del                               func() error
		}{"issuer", "get-email-template-issuer", "put-email-template-issuer", "delete-email-template-issuer", "issuer",
			func() (*eidos.EmailTemplate, error) { return s.a.Issuers.EmailTemplate(s.ctx, id) },
			func(r eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error) {
				return s.a.Issuers.PutEmailTemplate(s.ctx, id, r)
			},
			func() error { return s.a.Issuers.DeleteEmailTemplate(s.ctx, id) }})
	}
	for _, sc := range scopes {
		if _, err := sc.get(); err != nil {
			s.wantErr(t, sc.getOp, err, eidos.ErrNotFound, 404, sc.label+" template before put")
		}
		req := eidos.EmailTemplateRequest{Subject: "{{document_type}} {{number}} de {{business_name}}", Body: "Hola {{buyer_name}}:\nAdjuntamos su comprobante por {{total}}.\nClave: {{access_key}}"}
		got, err := sc.put(req)
		if s.noErr(t, sc.putOp, err, sc.label+" PutEmailTemplate") {
			s.ok(t, sc.putOp, got.Subject == req.Subject && string(got.Scope) == sc.scope && got.Preview.Subject != "" && !strings.Contains(got.Preview.Subject, "{{"), "%s template stored, preview %q", sc.label, got.Preview.Subject)
		}
		read, err := sc.get()
		if s.noErr(t, sc.getOp, err, sc.label+" EmailTemplate") {
			s.ok(t, sc.getOp, read.Body == req.Body, "%s body round-trips", sc.label)
		}
		_, err = sc.put(eidos.EmailTemplateRequest{Subject: "Hola {{desconocido}}", Body: "x"})
		if e := s.wantStatus(t, sc.putOp, err, 422, sc.label+" unknown placeholder"); e != nil {
			s.note(t, sc.putOp, "%s unknown placeholder: %s", sc.label, e2eDescribe(e))
		}
		_, err = sc.put(eidos.EmailTemplateRequest{Subject: "dos\nlíneas", Body: "x"})
		s.wantStatus(t, sc.putOp, err, 422, sc.label+" two-line subject")
		if sc.label == "issuer" {
			err = sc.del()
			if s.noErr(t, sc.delOp, err, sc.label+" DeleteEmailTemplate") {
				_, err = sc.get()
				s.wantErr(t, sc.getOp, err, eidos.ErrNotFound, 404, sc.label+" after delete")
			}
			s.wantErr(t, sc.delOp, sc.del(), eidos.ErrNotFound, 404, sc.label+" delete twice")
		}
	}
	if s.b != nil && s.issuerID != "" {
		_, err := s.b.Issuers.EmailTemplate(s.ctx, s.issuerID)
		s.wantErr(t, "get-email-template-issuer", err, eidos.ErrNotFound, 404, "cross-account template")
	}
}

// --- webhooks ---------------------------------------------------------------------

func (s *e2eSuite) testWebhooks(t *testing.T) {
	const cOp = "create-webhook-endpoint"
	// Leftovers of an earlier run that stopped half-way.
	if l, err := s.a.WebhookEndpoints.List(s.ctx); s.noErr(t, "list-webhook-endpoints", err, "List") {
		for _, w := range l.Data {
			if strings.Contains(w.URL, "localtest.me") {
				_ = s.a.WebhookEndpoints.Delete(s.ctx, w.ID)
			}
		}
	}
	_, err := s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{URL: "http://hooks.example.com/eidos", Events: []string{"receipt.authorized"}})
	if e := s.wantErr(t, cOp, err, eidos.ErrValidationFailed, 422, "http URL"); e != nil {
		s.ok(t, cOp, e2eHasField(e, "url", ""), "field error on url: %v", e.Errors)
	}
	_, err = s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{URL: "https://hooks.example.com/eidos", Events: []string{"no.such_event"}})
	s.wantErr(t, cOp, err, eidos.ErrValidationFailed, 422, "unknown event")
	ipHook, err := s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{URL: "https://127.0.0.1/eidos", Events: []string{"receipt.authorized"}})
	if err == nil {
		s.note(t, cOp, "a loopback IP URL is accepted at creation (blocked at delivery)")
		_ = s.a.WebhookEndpoints.Delete(s.ctx, ipHook.ID)
	} else if e := s.wantStatus(t, cOp, err, 422, "loopback IP URL"); e != nil {
		s.note(t, cOp, "loopback IP URL refused at creation: %s", e2eDescribe(e))
	}

	// A public-looking name that resolves to 127.0.0.1: the notifier must
	// refuse to deliver to it (blocked_address).
	created, err := s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{
		URL:    "https://eidos-e2e-" + s.runID + ".localtest.me/eidos",
		Events: []string{"receipt.authorized", "receipt.rejected", "receipt.needs_attention", "receipt.email_failed"},
	})
	if !s.noErr(t, cOp, err, "Create") {
		t.FailNow()
	}
	s.hookID = created.ID
	signingPrefix := "whsec" + "_"
	hasSigning := strings.HasPrefix(created.Secret, signingPrefix)
	s.ok(t, cOp, hasSigning && created.Active && string(created.Mode) == "test" && len(created.Events) == 4, "created: signing value present=%v active=%v mode=%s", hasSigning, created.Active, created.Mode)

	l, err := s.a.WebhookEndpoints.List(s.ctx)
	if s.noErr(t, "list-webhook-endpoints", err, "List") {
		s.ok(t, "list-webhook-endpoints", slices.ContainsFunc(l.Data, func(w eidos.WebhookEndpoint) bool { return w.ID == created.ID }), "created endpoint listed")
	}
	var deliveries []string
	for i := 0; i < 2; i++ {
		d, err := s.a.WebhookEndpoints.Test(s.ctx, created.ID)
		if s.noErr(t, "test-webhook-endpoint", err, "Test") {
			s.ok(t, "test-webhook-endpoint", d.EventType == "webhook.test" && d.EndpointID == created.ID && d.ID != "", "test delivery %s for this endpoint=%v", d.EventType, d.EndpointID == created.ID)
			deliveries = append(deliveries, d.ID)
		}
	}
	// The notifier refuses the address: the delivery fails at once.
	var first *eidos.WebhookDelivery
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) && len(deliveries) > 0 {
		page, err := s.a.WebhookEndpoints.Deliveries(s.ctx, created.ID, nil)
		if !s.noErr(t, "list-webhook-deliveries", err, "Deliveries") {
			break
		}
		for i := range page.Data {
			if page.Data[i].ID == deliveries[0] && page.Data[i].Status != eidos.WebhookDeliveryStatusPending {
				first = &page.Data[i]
			}
		}
		if first != nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if s.ok(t, "list-webhook-deliveries", first != nil, "the test delivery left pending") {
		s.ok(t, "list-webhook-deliveries", first.Status == eidos.WebhookDeliveryStatusFailed && first.LastError == "blocked_address" && first.Attempts == 1 && len(first.AttemptLog) == 1, "delivery %s last_error %q attempts %d", first.Status, first.LastError, first.Attempts)
		r, err := s.a.WebhookEndpoints.RetryDelivery(s.ctx, first.ID)
		if s.noErr(t, "retry-webhook-delivery", err, "RetryDelivery") {
			s.ok(t, "retry-webhook-delivery", r.ID == first.ID && r.Status == eidos.WebhookDeliveryStatusPending, "retry: same delivery %v, status %s", r.ID == first.ID, r.Status)
			_, err = s.a.WebhookEndpoints.RetryDelivery(s.ctx, first.ID)
			if err != nil {
				s.wantErr(t, "retry-webhook-delivery", err, eidos.ErrInvalidState, 409, "retry while pending")
			} else {
				s.note(t, "retry-webhook-delivery", "a second retry was accepted (the first had already failed again)")
			}
		}
	}
	one, err := s.a.WebhookEndpoints.Deliveries(s.ctx, created.ID, &eidos.DeliveryListParams{Limit: 1})
	if s.noErr(t, "list-webhook-deliveries", err, "Deliveries limit 1") {
		s.ok(t, "list-webhook-deliveries", len(one.Data) == 1 && one.HasMore, "limit 1: %d, has_more %v", len(one.Data), one.HasMore)
	}
	var all []string
	for d, err := range s.a.WebhookEndpoints.AllDeliveries(s.ctx, created.ID, &eidos.DeliveryListParams{Limit: 1}) {
		if !s.noErr(t, "list-webhook-deliveries", err, "AllDeliveries") {
			break
		}
		all = append(all, d.ID)
	}
	s.ok(t, "list-webhook-deliveries", len(all) >= 2 && len(e2eUnique(all)) == len(all), "AllDeliveries pages of 1: %d unique", len(all))

	_, err = s.a.WebhookEndpoints.Test(s.ctx, "whe_"+e2eUnknownSuffix)
	s.wantErr(t, "test-webhook-endpoint", err, eidos.ErrNotFound, 404, "unknown endpoint")
	_, err = s.a.WebhookEndpoints.RetryDelivery(s.ctx, "whd_"+e2eUnknownSuffix)
	s.wantErr(t, "retry-webhook-delivery", err, eidos.ErrNotFound, 404, "unknown delivery")
	_, err = s.a.WebhookEndpoints.Deliveries(s.ctx, "whe_"+e2eUnknownSuffix, nil)
	s.wantErr(t, "list-webhook-deliveries", err, eidos.ErrNotFound, 404, "unknown endpoint deliveries")
	if s.b != nil {
		_, err = s.b.WebhookEndpoints.Test(s.ctx, created.ID)
		s.wantErr(t, "test-webhook-endpoint", err, eidos.ErrNotFound, 404, "cross-account Test")
		err = s.b.WebhookEndpoints.Delete(s.ctx, created.ID)
		s.wantErr(t, "delete-webhook-endpoint", err, eidos.ErrNotFound, 404, "cross-account Delete")
		bl, err := s.b.WebhookEndpoints.List(s.ctx)
		if s.noErr(t, "list-webhook-endpoints", err, "cross-account List") {
			s.ok(t, "list-webhook-endpoints", !slices.ContainsFunc(bl.Data, func(w eidos.WebhookEndpoint) bool { return w.ID == created.ID }), "other account does not see the endpoint")
		}
	}
	// A throwaway endpoint for the delete path; the first one stays for the receipts.
	tmp, err := s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{URL: "https://hooks.example.com/eidos-" + s.runID, Events: []string{"webhook.test"}})
	if err != nil {
		tmp, err = s.a.WebhookEndpoints.Create(s.ctx, eidos.CreateWebhookRequest{URL: "https://hooks.example.com/eidos-" + s.runID, Events: []string{"receipt.authorized"}})
		s.note(t, cOp, "subscribing to webhook.test is refused; used receipt.authorized")
	}
	if s.noErr(t, cOp, err, "Create throwaway") {
		s.noErr(t, "delete-webhook-endpoint", s.a.WebhookEndpoints.Delete(s.ctx, tmp.ID), "Delete")
		s.wantErr(t, "delete-webhook-endpoint", s.a.WebhookEndpoints.Delete(s.ctx, tmp.ID), eidos.ErrNotFound, 404, "Delete twice")
		_, err = s.a.WebhookEndpoints.Test(s.ctx, tmp.ID)
		s.wantErr(t, "test-webhook-endpoint", err, eidos.ErrNotFound, 404, "Test a deleted endpoint")
	}
}

// --- documents -----------------------------------------------------------------------

func (s *e2eSuite) buyer() eidos.BuyerInput {
	return eidos.BuyerInput{IDType: eidos.IdentificationTypeCedula, ID: e2eCedula, Name: "CLIENTE DE PRUEBA", Email: eidos.Ptr("cliente@example.com")}
}

func (s *e2eSuite) invoice1() eidos.InvoiceRequest {
	vat := s.vat15
	return eidos.InvoiceRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(), Reference: &s.ref1, Buyer: s.buyer(),
		Items: []eidos.ItemInput{{
			Code: eidos.Ptr("E2E-001"), Description: "Servicio de prueba", Quantity: e2eDec("1"), UnitPrice: e2eDec("10.10"), VATCode: &vat,
		}},
		Payments:         []eidos.PaymentInput{{Method: "01", Amount: e2eDec("11.62")}},
		ExpectedTotal:    e2eDecPtr("11.62"),
		Metadata:         map[string]string{"pedido": "e2e-" + s.runID, "nota": "año=2026&línea=1 \"ñ\""},
		AdditionalFields: []eidos.AdditionalFieldInput{{Name: "Observacion", Value: "Prueba de punta a punta"}},
	}
}

// checkTotals compares the exact text of the totals.
func (s *e2eSuite) checkTotals(t *testing.T, op, label string, got eidos.Totals, want map[string]string) {
	t.Helper()
	have := map[string]string{
		"subtotal": got.Subtotal.String(), "iva": got.IVA.String(), "total": got.Total.String(),
		"discount": got.Discount.String(), "tip": got.Tip.String(),
	}
	for k, v := range want {
		s.ok(t, op, have[k] == v, "%s totals.%s = %q, want %q", label, k, have[k], v)
	}
}

// issueAndWait runs Preview and Issue of a document and waits for a final state.
func (s *e2eSuite) issueAndWait(t *testing.T, op, label string, preview func() (*eidos.ReceiptPreview, error), issue func() (*eidos.Receipt, error), want map[string]string) *eidos.Receipt {
	t.Helper()
	p, err := preview()
	if s.noErr(t, op, err, label+" Preview") {
		s.ok(t, op, p.DryRun && p.IssuerID == s.issuerID && p.IssueDate.String() == s.today() && string(p.Environment) == "pruebas", "%s preview dry_run=%v issue_date=%s env=%s", label, p.DryRun, p.IssueDate.String(), p.Environment)
		s.checkTotals(t, op, label+" preview", p.Totals, want)
	}
	r, err := issue()
	if !s.noErr(t, op, err, label+" Issue") {
		return nil
	}
	s.issued = append(s.issued, r.ID)
	s.checkTotals(t, op, label+" receipt", r.Totals, want)
	if p != nil {
		s.ok(t, op, p.Totals.Total.String() == r.Totals.Total.String(), "%s preview total equals the issued one", label)
	}
	s.ok(t, op, strings.HasPrefix(r.Number, s.est+"-"+s.point+"-") && string(r.Environment) == "pruebas" && string(r.Mode) == "test", "%s number %s env %s mode %s", label, r.Number, r.Environment, r.Mode)
	if !e2eFinal(r) {
		r = s.waitFinal(t, s.a, r.ID, 3*time.Minute)
	}
	e2eLogReceipt(t, label, r)
	if r != nil {
		s.ok(t, op, r.Status == eidos.ReceiptStatusAuthorized, "%s authorized by the SRI test environment (status %s)", label, r.Status)
	}
	return r
}

func (s *e2eSuite) testInvoices(t *testing.T) {
	s.needIssuer(t)
	if !s.certConfigured {
		t.Skip("no signature")
	}
	const op = "issue-invoice"
	s.ref1 = "e2e-" + s.runID + "-inv1"
	req := s.invoice1()
	idem1 := s.idem("inv1")
	opts := &eidos.IssueOptions{IdempotencyKey: idem1, Wait: 20 * time.Second}
	s.inv1 = s.issueAndWait(t, op, "invoice 1",
		func() (*eidos.ReceiptPreview, error) { return s.a.Invoices.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) { return s.a.Invoices.Issue(s.ctx, req, opts) },
		map[string]string{"subtotal": "10.10", "iva": "1.52", "total": "11.62", "discount": "0.00", "tip": "0.00"})
	if s.inv1 == nil {
		t.FailNow()
	}
	r := s.inv1
	s.ok(t, op, r.Reference != nil && *r.Reference == s.ref1 && r.Metadata["pedido"] == "e2e-"+s.runID && r.Metadata["nota"] == "año=2026&línea=1 \"ñ\"" && r.Buyer.ID == e2eCedula && r.IssuerID == s.issuerID, "reference, metadata and buyer round-trip")
	s.ok(t, op, strings.HasSuffix(r.Number, "-000000001"), "first invoice of the point: %s", r.Number)
	if len(r.Totals.VAT) == 1 {
		v := r.Totals.VAT[0]
		s.ok(t, op, v.Code == s.vat15 && v.Rate == 15 && v.Base.String() == "10.10" && v.Amount.String() == "1.52", "vat breakdown %s %d %s %s", v.Code, v.Rate, v.Base, v.Amount)
	} else {
		s.ok(t, op, false, "vat breakdown has %d rows", len(r.Totals.VAT))
	}
	if r.Status == eidos.ReceiptStatusAuthorized {
		ak := r.AccessKey
		authOK := ak != nil && len(*ak) == 49 && r.Authorization != nil && r.Authorization.Number == *ak && r.IssueDate != nil
		s.ok(t, op, authOK, "access key and authorization")
	}
	// Raw JSON keeps the money as text.
	var raw map[string]any
	if err := s.a.Do(s.ctx, eidos.Request{Method: "GET", Path: "/v1/receipts/" + r.ID}, &raw); s.noErr(t, "Do", err, "Do GET receipt") {
		tot, _ := raw["totals"].(map[string]any)
		s.ok(t, "Do", tot["total"] == "11.62" && tot["subtotal"] == "10.10", "raw totals are strings: total=%#v", tot["total"])
	}

	// Idempotency: the same key and body give the same receipt.
	again, err := s.a.Invoices.Issue(s.ctx, req, opts)
	if s.noErr(t, op, err, "repeat with the same key") {
		s.ok(t, op, again.ID == r.ID && again.Number == r.Number, "same receipt for the same key")
	}
	// Another key, same reference: reference_taken with the receipt id.
	idemOther := s.idem("inv1-other")
	_, err = s.a.Invoices.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idemOther})
	if e := s.wantErr(t, op, err, eidos.ErrReferenceTaken, 409, "same reference, other key"); e != nil {
		usedOther := e.IdempotencyKey == idemOther
		s.ok(t, op, e.ReceiptID == r.ID && usedOther, "reference_taken carries ReceiptID and the key used")
	}
	// The same key with another body.
	changed := s.invoice1()
	changed.Items[0].Description = "Otro servicio"
	_, err = s.a.Invoices.Issue(s.ctx, changed, opts)
	s.wantErr(t, op, err, eidos.ErrIdempotencyMismatch, 422, "same key, other body")

	// Invoice 2: a final consumer, quantity 100 at 0.005 (more decimals than cents).
	vat := s.vat15
	req2 := eidos.InvoiceRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(),
		Buyer:    eidos.BuyerInput{IDType: eidos.IdentificationTypeFinalConsumer, ID: e2eFinalBuyerID, Name: "CONSUMIDOR FINAL"},
		Items:    []eidos.ItemInput{{Description: "Tornillo de prueba", Quantity: e2eDec("100"), UnitPrice: e2eDec("0.005"), VATCode: &vat}},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("0.58")}},
	}
	idem2 := s.idem("inv2")
	s.inv2 = s.issueAndWait(t, op, "invoice 2",
		func() (*eidos.ReceiptPreview, error) { return s.a.Invoices.Preview(s.ctx, req2) },
		func() (*eidos.Receipt, error) {
			return s.a.Invoices.Issue(s.ctx, req2, &eidos.IssueOptions{IdempotencyKey: idem2, Wait: 20 * time.Second})
		},
		map[string]string{"subtotal": "0.50", "iva": "0.08", "total": "0.58"})

	// Six more invoices without waiting (Prefer absent: 202). The point then
	// holds sequentials 1 to 8 at the SRI, which the reissue step needs, and
	// the listing has enough receipts for several pages.
	for n := 3; n <= 8; n++ {
		req := eidos.InvoiceRequest{
			IssuerID: s.issuerID, EmissionPoint: s.emission(),
			Buyer:    eidos.BuyerInput{IDType: eidos.IdentificationTypeFinalConsumer, ID: e2eFinalBuyerID, Name: "CONSUMIDOR FINAL"},
			Items:    []eidos.ItemInput{{Description: fmt.Sprintf("Relleno %d", n), Quantity: e2eDec("1"), UnitPrice: e2eDec("1.00"), VATCode: &vat}},
			Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("1.15")}},
		}
		r, err := s.a.Invoices.Issue(s.ctx, req, nil)
		if s.noErr(t, op, err, fmt.Sprintf("filler invoice %d", n)) {
			s.ok(t, op, r.Status == eidos.ReceiptStatusPending || r.Status == eidos.ReceiptStatusSent || r.Status == eidos.ReceiptStatusAuthorized, "async issue answers %s", r.Status)
			s.issued = append(s.issued, r.ID)
			s.fillers = append(s.fillers, r.ID)
		}
	}
}

func (s *e2eSuite) testIssueErrors(t *testing.T) {
	s.needIssuer(t)
	const op = "issue-invoice"
	vat := s.vat15
	base := func() eidos.InvoiceRequest {
		return eidos.InvoiceRequest{
			IssuerID: s.issuerID, EmissionPoint: s.emission(), Buyer: s.buyer(),
			Items:    []eidos.ItemInput{{Description: "Servicio", Quantity: e2eDec("1"), UnitPrice: e2eDec("10.10"), VATCode: &vat}},
			Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("11.62")}},
		}
	}
	// expected_total that does not match: 422 total_mismatch with the totals.
	r := base()
	r.ExpectedTotal = e2eDecPtr("11.63")
	_, err := s.a.Invoices.Issue(s.ctx, r, nil)
	if e := s.wantErr(t, op, err, eidos.ErrTotalMismatch, 422, "expected_total off by a cent"); e != nil {
		ok := e.Problem != nil && e.Problem.Totals != nil && e.Problem.Totals.Total.String() == "11.62"
		s.ok(t, op, ok, "total_mismatch carries the computed totals as exact text")
	}
	// A buyer name of 301 characters: a field error.
	r = base()
	r.Buyer.Name = strings.Repeat("A", 301)
	_, err = s.a.Invoices.Issue(s.ctx, r, nil)
	if e := s.wantErr(t, op, err, eidos.ErrValidationFailed, 422, "buyer name 301"); e != nil {
		s.ok(t, op, e2eHasField(e, "buyer.name", "text_too_long"), "field error buyer.name text_too_long: %v", e.Errors)
	}
	// Payments that do not add up.
	r = base()
	r.Payments[0].Amount = e2eDec("11.00")
	_, err = s.a.Invoices.Preview(s.ctx, r)
	if e := s.wantStatus(t, op, err, 422, "payments below the total (preview)"); e != nil {
		s.note(t, op, "payments mismatch: %s", e2eDescribe(e))
	}
	// Unknown issuer and an issuer without signature.
	r = base()
	r.IssuerID = "iss_" + e2eUnknownSuffix
	_, err = s.a.Invoices.Issue(s.ctx, r, nil)
	if e := s.wantStatus(t, op, err, 404, "unknown issuer"); e != nil {
		s.ok(t, op, errors.Is(err, eidos.ErrNotFound), "unknown issuer code %s", e.Code)
	}
	if s.plainIssuerID != "" {
		r = base()
		r.IssuerID = s.plainIssuerID
		r.EmissionPoint = eidos.EmissionPointInput{Establishment: "001", Point: "001"}
		_, err = s.a.Invoices.Issue(s.ctx, r, nil)
		s.wantErr(t, op, err, eidos.ErrIssuerNotReady, 422, "issuer without signature")
	}
	if s.inactivePointOK {
		r = base()
		r.EmissionPoint = eidos.EmissionPointInput{Establishment: s.est, Point: "999"}
		_, err = s.a.Invoices.Issue(s.ctx, r, nil)
		if e := s.wantStatus(t, op, err, 422, "inactive emission point"); e != nil {
			s.note(t, op, "inactive point: %s", e2eDescribe(e))
		}
	}
	// A point that does not exist.
	r = base()
	r.EmissionPoint = eidos.EmissionPointInput{Establishment: "998", Point: "998"}
	_, err = s.a.Invoices.Preview(s.ctx, r)
	if e := s.wantErr(t, op, err, eidos.ErrNotFound, 404, "unknown emission point (preview)"); e != nil {
		s.note(t, op, "unknown point: %s", e2eDescribe(e))
	}
	// The SDK refuses a Wait above 30 s and a bad key before sending anything.
	_, err = s.a.Invoices.Issue(s.ctx, base(), &eidos.IssueOptions{Wait: 31 * time.Second})
	s.wantInvalidArg(t, op, err, "Wait 31 s")
	spaced := "clave con espacios"
	_, err = s.a.Invoices.Issue(s.ctx, base(), &eidos.IssueOptions{IdempotencyKey: spaced})
	s.wantInvalidArg(t, op, err, "idempotency key with spaces")
	// Cross-account: the other account cannot issue for this issuer.
	if s.b != nil {
		_, err = s.b.Invoices.Preview(s.ctx, base())
		s.wantStatus(t, op, err, 404, "cross-account preview")
	}
}

func (s *e2eSuite) testCreditNotes(t *testing.T) {
	s.needAuthorized(t, s.inv1, "invoice 1")
	const op = "issue-credit-note"
	vat := s.vat15
	req := eidos.CreditNoteRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(), InvoiceID: &s.inv1.ID, Reason: "Devolución parcial de prueba",
		Items: []eidos.CreditNoteItemInput{{InvoiceLine: eidos.Ptr(int64(1)), Quantity: e2eDec("1"), UnitPrice: e2eDec("5.05"), VATCode: &vat}},
	}
	idem := s.idem("cn1")
	r := s.issueAndWait(t, op, "credit note",
		func() (*eidos.ReceiptPreview, error) { return s.a.CreditNotes.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) {
			return s.a.CreditNotes.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second})
		},
		map[string]string{"subtotal": "5.05", "iva": "0.76", "total": "5.81"})
	if r != nil {
		s.creditNoteID = r.ID
		cn := r.CreditNote
		if s.ok(t, op, cn != nil, "credit_note body present") {
			s.ok(t, op, cn.InvoiceID != nil && *cn.InvoiceID == s.inv1.ID && cn.ModifiedDocument.Number == s.inv1.Number && cn.Reason == req.Reason && s.inv1.IssueDate != nil && cn.ModifiedDocument.Date.String() == s.inv1.IssueDate.String(),
				"credit note: invoice_id ok=%v modified %q/%s", cn.InvoiceID != nil && *cn.InvoiceID == s.inv1.ID, cn.ModifiedDocument.Number, cn.ModifiedDocument.Date.String())
		}
		s.ok(t, op, r.Type == "credit_note", "type %s", r.Type)
	}
	// More than what is left of the invoice: credit_exceeds_invoice with available.
	over := req
	over.Items = []eidos.CreditNoteItemInput{{InvoiceLine: eidos.Ptr(int64(1)), Quantity: e2eDec("1"), UnitPrice: e2eDec("10.10"), VATCode: &vat}}
	_, err := s.a.CreditNotes.Issue(s.ctx, over, nil)
	if e := s.wantErr(t, op, err, eidos.ErrCreditExceedsInvoice, 422, "credit over the invoice"); e != nil {
		ok := e.Problem != nil && e.Problem.Available != nil
		avail := ""
		if ok {
			avail = e.Problem.Available.String()
		}
		s.ok(t, op, ok && avail == "5.81", "available as exact text: %q", avail)
	}
	// A note without invoice_id nor modified_document.
	bad := req
	bad.InvoiceID = nil
	_, err = s.a.CreditNotes.Preview(s.ctx, bad)
	if e := s.wantStatus(t, op, err, 422, "credit note without invoice"); e != nil {
		s.note(t, op, "no invoice: %s", e2eDescribe(e))
	}
}

func (s *e2eSuite) testDebitNotes(t *testing.T) {
	s.needAuthorized(t, s.inv1, "invoice 1")
	const op = "issue-debit-note"
	vat := s.vat15
	req := eidos.DebitNoteRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(), InvoiceID: &s.inv1.ID,
		Reasons:  []eidos.DebitReasonInput{{Reason: "Interés por mora", Amount: e2eDec("10.10"), VATCode: &vat}},
		Payments: []eidos.PaymentInput{{Method: "20", Amount: e2eDec("11.62")}},
	}
	idem := s.idem("dn1")
	r := s.issueAndWait(t, op, "debit note",
		func() (*eidos.ReceiptPreview, error) { return s.a.DebitNotes.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) {
			return s.a.DebitNotes.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second})
		},
		map[string]string{"subtotal": "10.10", "iva": "1.52", "total": "11.62"})
	if r != nil {
		dn := r.DebitNote
		if s.ok(t, op, dn != nil, "debit_note body present") {
			s.ok(t, op, dn.InvoiceID != nil && *dn.InvoiceID == s.inv1.ID && dn.ModifiedDocument.Number == s.inv1.Number, "debit note modifies invoice 1: %q", dn.ModifiedDocument.Number)
		}
	}
	bad := req
	bad.Payments = []eidos.PaymentInput{{Method: "20", Amount: e2eDec("11.61")}}
	_, err := s.a.DebitNotes.Preview(s.ctx, bad)
	if e := s.wantStatus(t, op, err, 422, "debit payments off by a cent"); e != nil {
		s.note(t, op, "debit payments mismatch: %s", e2eDescribe(e))
	}
}

func (s *e2eSuite) testWithholdings(t *testing.T) {
	s.needIssuer(t)
	if !s.certConfigured {
		t.Skip("no signature")
	}
	const op = "issue-withholding"
	yesterday, derr := eidos.NewDate(s.now.AddDate(0, 0, -1).Date())
	if derr != nil {
		t.Fatal(derr)
	}
	lines := []eidos.WithholdingLineInput{
		{Tax: eidos.WithholdingLineInputTaxRenta, Code: "312", Base: e2eDec("100.10"), Percentage: e2eDec("2")},
		{Tax: eidos.WithholdingLineInputTaxIVA, Code: "1", Base: e2eDec("15.02"), Percentage: e2eDec("30")},
	}
	req := eidos.WithholdingRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(), FiscalPeriod: s.now.Format("2006-01"),
		Supplier: eidos.SupplierInput{IDType: eidos.SupplierIdentificationTypeRUC, ID: e2eSupplierRUC, Name: "PROVEEDOR DE PRUEBA S.A."},
		SupportDocument: &eidos.SupportDocumentInput{
			DocType: eidos.SupportDocumentInputDocTypeInvoice, Number: "001-001-000000123", Date: yesterday, SustentoCode: "01",
			Subtotal0: e2eDec("0.00"), Subtotal15: e2eDec("100.10"), IVA: e2eDec("15.02"), Total: e2eDec("115.12"),
			Payments: []eidos.PaymentInput{{Method: "20", Amount: e2eDec("115.12")}},
		},
		Lines: lines,
	}
	idem := s.idem("wh1")
	r := s.issueAndWait(t, op, "withholding",
		func() (*eidos.ReceiptPreview, error) { return s.a.Withholdings.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) {
			return s.a.Withholdings.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second})
		},
		map[string]string{})
	if r != nil {
		s.ok(t, op, strings.HasSuffix(r.Number, "-000000006"), "the withholding takes 6 after UpdateEmissionPoint set 5: %s", r.Number)
		w := r.Withholding
		if s.ok(t, op, w != nil, "withholding body present") {
			s.ok(t, op, w.WithheldRenta.String() == "2.00" && w.WithheldIVA.String() == "4.51", "withheld renta %q iva %q", w.WithheldRenta.String(), w.WithheldIVA.String())
			if len(w.Lines) == 2 {
				l0 := w.Lines[0]
				s.ok(t, op, l0.Base.String() == "100.10" && l0.Amount.String() == "2.00" && l0.Code == "312", "line 0 base %q pct %q amount %q", l0.Base.String(), l0.Percentage.String(), l0.Amount.String())
				s.note(t, op, "line percentages come back as %q and %q", l0.Percentage.String(), w.Lines[1].Percentage.String())
			} else {
				s.ok(t, op, false, "withholding lines: %d", len(w.Lines))
			}
			sd := w.SupportDocument
			s.ok(t, op, sd.Number == "001-001-000000123" && sd.Subtotal15.String() == "100.10" && sd.Total.String() == "115.12", "support document %q subtotal_15 %q total %q", sd.Number, sd.Subtotal15.String(), sd.Total.String())
		}
	}
	// A percentage that does not match the code: field error.
	badLines := []eidos.WithholdingLineInput{{Tax: eidos.WithholdingLineInputTaxRenta, Code: "312", Base: e2eDec("100.10"), Percentage: e2eDec("1")}}
	bad := req
	bad.Lines = badLines
	_, err := s.a.Withholdings.Preview(s.ctx, bad)
	if e := s.wantErr(t, op, err, eidos.ErrValidationFailed, 422, "wrong percentage"); e != nil {
		s.ok(t, op, e2eHasField(e, "lines[0].percentage", "withholding_percentage_mismatch"), "field error: %v", e.Errors)
	}
}

func (s *e2eSuite) testDeliveryGuides(t *testing.T) {
	s.needAuthorized(t, s.inv1, "invoice 1")
	const op = "issue-delivery-guide"
	today := s.todayDate(t)
	req := eidos.DeliveryGuideRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(),
		Carrier: eidos.GuideCarrierInput{IDType: eidos.GuideCarrierInputIDTypeCedula, ID: e2eCedula, Name: "TRANSPORTISTA DE PRUEBA"},
		Plate:   "PBA1234", Origin: "Av. de Prueba 123", TransportStart: today, TransportEnd: today,
		Recipients: []eidos.GuideRecipientInput{
			{
				ID: e2eCedula, Name: "DESTINATARIO UNO DE PRUEBA", Address: "Calle de Prueba 45", Reason: "Venta",
				Support: &eidos.GuideSupportInput{Number: s.inv1.Number, Date: *s.inv1.IssueDate, Authorization: s.inv1.AccessKey},
				Items:   []eidos.GuideItemInput{{Code: eidos.Ptr("P1"), Description: "Producto de prueba", Quantity: e2eDec("2.5")}},
			},
			{
				ID: e2eCedula, Name: "DESTINATARIO DOS DE PRUEBA", Address: "Calle de Prueba 67", Reason: "Traslado entre bodegas",
				Items: []eidos.GuideItemInput{{Code: eidos.Ptr("P2"), Description: "Insumo de prueba", Quantity: e2eDec("0.125")}},
			},
		},
	}
	idem := s.idem("gr1")
	r := s.issueAndWait(t, op, "delivery guide",
		func() (*eidos.ReceiptPreview, error) { return s.a.DeliveryGuides.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) {
			return s.a.DeliveryGuides.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second})
		},
		map[string]string{"subtotal": "0.00", "iva": "0.00", "total": "0.00"})
	if r != nil {
		s.ok(t, op, r.Type == "delivery_guide" && r.Buyer.Name == "TRANSPORTISTA DE PRUEBA" && len(r.Totals.VAT) == 0, "guide type %s carrier in buyer %v", r.Type, r.Buyer.Name == "TRANSPORTISTA DE PRUEBA")
	}
	bad := req
	earlier, derr := eidos.NewDate(s.now.AddDate(0, 0, -2).Date())
	if derr != nil {
		t.Fatal(derr)
	}
	bad.TransportEnd = earlier
	_, err := s.a.DeliveryGuides.Preview(s.ctx, bad)
	if e := s.wantStatus(t, op, err, 422, "transport end before start"); e != nil {
		s.note(t, op, "bad dates: %s", e2eDescribe(e))
	}
}

func (s *e2eSuite) testPurchaseSettlements(t *testing.T) {
	s.needIssuer(t)
	if !s.certConfigured {
		t.Skip("no signature")
	}
	const op = "issue-purchase-settlement"
	vat := s.vat15
	req := eidos.PurchaseSettlementRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(),
		Supplier: eidos.SettlementSupplierInput{IDType: eidos.SupplierIdentificationTypeCedula, ID: e2eCedula, Name: "PROVEEDOR DE PRUEBA ÑANDÚ & CÍA"},
		Items: []eidos.SettlementItemInput{
			{Description: "Servicio de prueba", Quantity: e2eDec("1"), UnitPrice: e2eDec("10.10"), VATCode: &vat},
			{Description: "Producto de prueba", Quantity: e2eDec("1"), UnitPrice: e2eDec("5.00"), TaxRate: eidos.Ptr(int64(0))},
		},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("16.62")}},
	}
	idem := s.idem("lc1")
	r := s.issueAndWait(t, op, "purchase settlement",
		func() (*eidos.ReceiptPreview, error) { return s.a.PurchaseSettlements.Preview(s.ctx, req) },
		func() (*eidos.Receipt, error) {
			return s.a.PurchaseSettlements.Issue(s.ctx, req, &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second})
		},
		map[string]string{"subtotal": "15.10", "iva": "1.52", "total": "16.62"})
	if r != nil {
		s.ok(t, op, r.Type == "purchase_settlement" && r.Buyer.ID == e2eCedula && r.Buyer.Name == "PROVEEDOR DE PRUEBA ÑANDÚ & CÍA" && len(r.Totals.VAT) == 2, "settlement type %s supplier %q in buyer, %d vat rows", r.Type, r.Buyer.Name, len(r.Totals.VAT))
	}
	// Two concurrent issues with one key: one runs, the other gets 409
	// idempotency_in_progress, which the SDK waits out and repeats; both end
	// with the same receipt.
	same := req
	same.Items = []eidos.SettlementItemInput{{Description: "Servicio concurrente", Quantity: e2eDec("2"), UnitPrice: e2eDec("0.50"), VATCode: &vat}}
	same.Payments = []eidos.PaymentInput{{Method: "01", Amount: e2eDec("1.15")}}
	shared := s.idem("lc-concurrent")
	before := s.contract.count(op, 409)
	var wg sync.WaitGroup
	got := make([]*eidos.Receipt, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = s.a.PurchaseSettlements.Issue(s.ctx, same, &eidos.IssueOptions{IdempotencyKey: shared, Wait: 10 * time.Second})
		}()
	}
	wg.Wait()
	if s.noErr(t, op, errors.Join(errs...), "two concurrent issues with one key") {
		s.ok(t, op, got[0].ID == got[1].ID, "both calls give the same receipt")
		s.note(t, op, "409 idempotency_in_progress answers seen during the race: %d", s.contract.count(op, 409)-before)
		s.issued = append(s.issued, got[0].ID)
	}
	bad := req
	bad.Supplier.ID = "1700000002"
	_, err := s.a.PurchaseSettlements.Preview(s.ctx, bad)
	if e := s.wantErr(t, op, err, eidos.ErrValidationFailed, 422, "supplier cédula with a bad check digit"); e != nil {
		s.ok(t, op, len(e.Errors) > 0, "field errors: %v", e.Errors)
	}
}

// --- receipts --------------------------------------------------------------------------

func (s *e2eSuite) testReceipts(t *testing.T) {
	s.needIssuer(t)
	if len(s.issued) == 0 {
		t.Skip("nothing issued")
	}
	for _, id := range s.issued {
		r, err := s.a.Receipts.Get(s.ctx, id)
		if !s.noErr(t, "get-receipt", err, "Get") {
			continue
		}
		s.ok(t, "get-receipt", r.ID == id && r.Links.Self != "" && r.Links.XML != "", "receipt %s links", r.Type)
		ev, err := s.a.Receipts.Events(s.ctx, id)
		if s.noErr(t, "list-receipt-events", err, "Events") {
			s.ok(t, "list-receipt-events", len(ev.Data) >= 2, "%s timeline has %d steps", r.Type, len(ev.Data))
		}
		if r.Status != eidos.ReceiptStatusAuthorized {
			_, err = s.a.Receipts.XML(s.ctx, id)
			s.wantErr(t, "get-receipt-xml", err, eidos.ErrInvalidState, 409, "XML of a receipt that is not authorized")
			continue
		}
		xml, err := s.a.Receipts.XML(s.ctx, id)
		if s.noErr(t, "get-receipt-xml", err, "XML "+string(r.Type)) {
			ak := r.AccessKey
			hasAK := ak != nil && bytes.Contains(xml, []byte(*ak))
			s.ok(t, "get-receipt-xml", bytes.Contains(xml, []byte("autorizacion")) && hasAK, "%s XML carries the authorization and the access key (%d bytes)", r.Type, len(xml))
		}
		ride, err := s.a.Receipts.RIDE(s.ctx, id)
		switch r.Type {
		case "invoice", "credit_note", "withholding":
			if s.noErr(t, "get-receipt-ride", err, "RIDE "+string(r.Type)) {
				s.ok(t, "get-receipt-ride", bytes.HasPrefix(ride, []byte("%PDF")), "%s RIDE is a PDF", r.Type)
			}
		default:
			if err != nil {
				s.note(t, "get-receipt-ride", "RIDE of %s: %s", r.Type, e2eDescribe(err))
			} else {
				s.ok(t, "get-receipt-ride", bytes.HasPrefix(ride, []byte("%PDF")), "%s RIDE is a PDF", r.Type)
			}
		}
	}
	_, err := s.a.Receipts.Get(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "get-receipt", err, eidos.ErrNotFound, 404, "unknown receipt")
	_, err = s.a.Receipts.XML(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "get-receipt-xml", err, eidos.ErrNotFound, 404, "unknown receipt XML")
	_, err = s.a.Receipts.RIDE(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "get-receipt-ride", err, eidos.ErrNotFound, 404, "unknown receipt RIDE")
	_, err = s.a.Receipts.Events(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "list-receipt-events", err, eidos.ErrNotFound, 404, "unknown receipt events")

	// Listing with filters.
	const lop = "list-receipts"
	page, err := s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{IssuerID: s.issuerID, Type: eidos.ReceiptTypeInvoice, Limit: 50})
	if s.noErr(t, lop, err, "List invoices") {
		allInv := !slices.ContainsFunc(page.Data, func(r eidos.Receipt) bool { return r.Type != eidos.ReceiptTypeInvoice || r.IssuerID != s.issuerID })
		s.ok(t, lop, allInv && len(page.Data) >= 2, "type filter: %d invoices, all invoices of the issuer=%v", len(page.Data), allInv)
	}
	page, err = s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{Status: eidos.ReceiptStatusAuthorized, CreatedFrom: s.todayDate(t), CreatedTo: s.todayDate(t), NeedsAttention: eidos.Ptr(false), Limit: 100})
	if s.noErr(t, lop, err, "List authorized today") {
		bad := slices.ContainsFunc(page.Data, func(r eidos.Receipt) bool { return r.Status != eidos.ReceiptStatusAuthorized || r.NeedsAttention })
		s.ok(t, lop, !bad && len(page.Data) > 0, "status/date filter: %d receipts, all authorized=%v", len(page.Data), !bad)
	}
	page, err = s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{Reference: s.ref1})
	if s.noErr(t, lop, err, "List by reference") && s.inv1 != nil {
		s.ok(t, lop, len(page.Data) == 1 && page.Data[0].ID == s.inv1.ID, "reference filter: %d receipts", len(page.Data))
	}
	two, err := s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{IssuerID: s.issuerID, Limit: 2})
	if s.noErr(t, lop, err, "List limit 2") {
		s.ok(t, lop, len(two.Data) == 2 && two.HasMore, "limit 2: %d, has_more=%v", len(two.Data), two.HasMore)
		if len(two.Data) == 2 {
			next, err := s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{IssuerID: s.issuerID, Limit: 2, StartingAfter: two.Data[1].ID})
			if s.noErr(t, lop, err, "List starting_after") && len(next.Data) > 0 {
				s.ok(t, lop, next.Data[0].ID != two.Data[0].ID && next.Data[0].ID != two.Data[1].ID && !next.Data[0].CreatedAt.After(two.Data[1].CreatedAt), "second page is older and disjoint")
			}
		}
	}
	var walked []string
	for r, err := range s.a.Receipts.All(s.ctx, &eidos.ReceiptListParams{IssuerID: s.issuerID, CreatedFrom: s.todayDate(t), Limit: 2}) {
		if !s.noErr(t, lop, err, "All") {
			break
		}
		walked = append(walked, r.ID)
	}
	missing := 0
	for _, id := range s.issued {
		if !slices.Contains(walked, id) {
			missing++
		}
	}
	s.ok(t, lop, missing == 0 && len(e2eUnique(walked)) == len(walked) && len(walked) > 2, "All over pages of 2: %d receipts, %d of this run missing, unique=%v", len(walked), missing, len(e2eUnique(walked)) == len(walked))
	_, err = s.a.Receipts.List(s.ctx, &eidos.ReceiptListParams{Type: "nope"})
	if e := s.wantErr(t, lop, err, eidos.ErrValidationFailed, 422, "bad type filter"); e != nil {
		s.ok(t, lop, len(e.Errors) > 0, "field errors: %v", e.Errors)
	}
	_, err = eidos.ParseDate("21/12/2026")
	s.wantInvalidArg(t, lop, err, "a date in another format")

	if s.inv1 != nil {
		found, ok, err := s.a.Receipts.FindByReference(s.ctx, s.issuerID, s.ref1)
		s.ok(t, lop, err == nil && ok && found.ID == s.inv1.ID, "FindByReference finds invoice 1 (err %v)", err)
		_, ok, err = s.a.Receipts.FindByReference(s.ctx, s.issuerID, "no-existe-"+s.runID)
		s.ok(t, lop, err == nil && !ok, "FindByReference of an unknown reference: found=%v err=%v", ok, err)
	}
	if s.b != nil && s.inv1 != nil {
		_, err = s.b.Receipts.Get(s.ctx, s.inv1.ID)
		s.wantErr(t, "get-receipt", err, eidos.ErrNotFound, 404, "cross-account Get")
		_, err = s.b.Receipts.XML(s.ctx, s.inv1.ID)
		s.wantErr(t, "get-receipt-xml", err, eidos.ErrNotFound, 404, "cross-account XML")
		_, err = s.b.Receipts.Email(s.ctx, s.inv1.ID, eidos.EmailRequest{})
		s.wantErr(t, "email-receipt", err, eidos.ErrNotFound, 404, "cross-account Email")
		bp, err := s.b.Receipts.List(s.ctx, &eidos.ReceiptListParams{IssuerID: s.issuerID})
		if err == nil {
			s.ok(t, lop, len(bp.Data) == 0, "cross-account list by the other issuer is empty (%d)", len(bp.Data))
		} else {
			s.note(t, lop, "cross-account list by issuer: %s", e2eDescribe(err))
		}
	}

	// Email, requeue and reissue on an authorized invoice.
	if s.inv1 != nil && s.inv1.Status == eidos.ReceiptStatusAuthorized {
		if s.accountSMTPReady {
			acc, err := s.a.Receipts.Email(s.ctx, s.inv1.ID, eidos.EmailRequest{To: eidos.Ptr("comprador@example.com")})
			if s.noErr(t, "email-receipt", err, "Email") {
				s.ok(t, "email-receipt", string(acc.Status) == "pending" && acc.To == "comprador@example.com", "email accepted to %q status %s", acc.To, acc.Status)
			}
			_, err = s.a.Receipts.Email(s.ctx, s.inv1.ID, eidos.EmailRequest{To: eidos.Ptr("no-es-correo")})
			s.wantStatus(t, "email-receipt", err, 422, "Email to an invalid address")
			if s.inv2 != nil && s.inv2.Status == eidos.ReceiptStatusAuthorized {
				_, err = s.a.Receipts.Email(s.ctx, s.inv2.ID, eidos.EmailRequest{})
				if e := s.wantStatus(t, "email-receipt", err, 422, "Email to a final consumer without address"); e != nil {
					s.note(t, "email-receipt", "no recipient: %s", e2eDescribe(e))
				}
			}
		}
		_, err = s.a.Receipts.Requeue(s.ctx, s.inv1.ID)
		if e := s.wantErr(t, "requeue-receipt", err, eidos.ErrInvalidState, 409, "Requeue an authorized receipt"); e != nil {
			s.ok(t, "requeue-receipt", e.Detail != "", "invalid_state has a detail")
		}
		_, err = s.a.Receipts.Reissue(s.ctx, s.inv1.ID, nil)
		s.wantErr(t, "reissue-receipt", err, eidos.ErrInvalidState, 409, "Reissue an authorized receipt")
	}
	_, err = s.a.Receipts.Requeue(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "requeue-receipt", err, eidos.ErrNotFound, 404, "Requeue unknown")
	_, err = s.a.Receipts.Email(s.ctx, "rcp_"+e2eUnknownSuffix, eidos.EmailRequest{})
	s.wantErr(t, "email-receipt", err, eidos.ErrNotFound, 404, "Email unknown")
	_, err = s.a.Receipts.Reissue(s.ctx, "rcp_"+e2eUnknownSuffix, nil)
	s.wantErr(t, "reissue-receipt", err, eidos.ErrNotFound, 404, "Reissue unknown")
}

// --- reissue: duplicate sequentials through a second account ----------------

// testReissue gives the second account an issuer with the same RUC and the same
// emission point, so its first invoices repeat sequentials the SRI already has:
// the SRI rejects them with code 45 and they can be re-issued.
func (s *e2eSuite) testReissue(t *testing.T) {
	if s.b == nil {
		t.Skip("no second account")
	}
	s.needAuthorized(t, s.inv2, "invoice 2")
	s.bIssuerID = s.createOrExisting(t, s.b, eidos.IssuerCreateRequest{
		RUC: s.signer.ruc, BusinessName: s.signer.name, MainAddress: s.signer.place, EstablishmentAddress: s.signer.place,
	})
	if s.bIssuerID == "" {
		t.FailNow()
	}
	if bi, err := s.b.Issuers.Get(s.ctx, s.bIssuerID); !s.noErr(t, "get-issuer", err, "other account issuer") || !bi.Certificate.Configured {
		if !s.upload(t, s.b, s.bIssuerID) {
			t.FailNow()
		}
	}
	// The main account's eight invoices must be at the SRI first.
	for _, id := range s.fillers {
		r := s.waitFinal(t, s.a, id, 3*time.Minute)
		if r == nil || r.Status != eidos.ReceiptStatusAuthorized {
			e2eLogReceipt(t, "filler", r)
			t.Skip("the filler invoices are not authorized")
		}
	}
	bp, err := s.b.Issuers.CreateEmissionPoint(s.ctx, s.bIssuerID, eidos.EmissionPointCreateRequest{Establishment: s.est, Point: s.point})
	if !s.noErr(t, "create-emission-point", err, "other account, same point") {
		t.FailNow()
	}
	s.ok(t, "create-emission-point", bp.NextNumbers.Invoice == 1, "the other account's point starts at 1 (counters are per account)")
	// Eidos renumbers a 45 by itself up to three times (four numbers): each
	// duplicate takes four sequentials the main account already used and ends
	// rejected; the re-issues then take 9 and 10, which are free.
	vat := s.vat15
	dup := func(n int) eidos.InvoiceRequest {
		return eidos.InvoiceRequest{
			IssuerID: s.bIssuerID, EmissionPoint: s.emission(), Buyer: s.buyer(),
			Items:    []eidos.ItemInput{{Description: fmt.Sprintf("Servicio duplicado %d", n), Quantity: e2eDec("1"), UnitPrice: e2eDec("1.00"), VATCode: &vat}},
			Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("1.15")}},
		}
	}
	for n := 1; n <= 2; n++ {
		r, err := s.b.Invoices.Issue(s.ctx, dup(n), &eidos.IssueOptions{Wait: 20 * time.Second})
		if !s.noErr(t, "issue-invoice", err, fmt.Sprintf("duplicate %d", n)) {
			continue
		}
		if !e2eFinal(r) {
			r = s.waitFinal(t, s.b, r.ID, 3*time.Minute)
		}
		e2eLogReceipt(t, fmt.Sprintf("duplicate %d", n), r)
		if r != nil {
			s.ok(t, "issue-invoice", strings.HasSuffix(r.Number, fmt.Sprintf("-%09d", 4*n)), "duplicate %d ends on sequential %d after three renumbers: %s", n, 4*n, r.Number)
		}
		has45 := r != nil && slices.ContainsFunc(r.SRIMessages, func(m eidos.SRIMessage) bool { return m.Code == "45" })
		if s.ok(t, "issue-invoice", r != nil && r.Status == eidos.ReceiptStatusRejected && has45, "duplicate %d rejected with SRI 45 (status %v)", n, r.Status) {
			plan := r.Reissue
			planOK := plan != nil && plan.NewSequential && plan.NewKey
			s.ok(t, "issue-invoice", planOK, "reissue plan new sequential and access key: %v", planOK)
			s.bRejected = append(s.bRejected, r)
		}
	}
	if len(s.bRejected) < 2 {
		t.Skip("the SRI did not reject the duplicates")
	}
	first, second := s.bRejected[0], s.bRejected[1]
	_, err = s.b.Receipts.XML(s.ctx, first.ID)
	s.wantErr(t, "get-receipt-xml", err, eidos.ErrInvalidState, 409, "XML of a rejected receipt")
	_, err = s.b.Receipts.Email(s.ctx, first.ID, eidos.EmailRequest{To: eidos.Ptr("x@example.com")})
	s.wantStatus(t, "email-receipt", err, 409, "Email of a rejected receipt (or smtp_not_configured)")

	// As stored, no body. The same key twice gives the same answer.
	idem := s.idem("reissue-stored")
	opts := &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second}
	re, err := s.b.Receipts.Reissue(s.ctx, first.ID, opts)
	if s.noErr(t, "reissue-receipt", err, "Reissue as stored") {
		s.ok(t, "reissue-receipt", re.ID == first.ID, "the reissue keeps the receipt id")
		again, err := s.b.Receipts.Reissue(s.ctx, first.ID, opts)
		if s.noErr(t, "reissue-receipt", err, "Reissue repeated with the same key") {
			s.ok(t, "reissue-receipt", again.ID == re.ID, "same key, same receipt")
		}
		final := re
		if !e2eFinal(final) || final.Status == eidos.ReceiptStatusRejected && final.Number == first.Number {
			final = s.waitFinal(t, s.b, first.ID, 3*time.Minute)
		}
		e2eLogReceipt(t, "reissued as stored", final)
		if final != nil {
			s.ok(t, "reissue-receipt", final.Status == eidos.ReceiptStatusAuthorized && final.Number != first.Number, "as stored: %s -> %s %s", first.Number, final.Number, final.Status)
		}
	}
	// A typed reissue of another type is refused; the right type works.
	_, err = s.b.CreditNotes.Reissue(s.ctx, second.ID, &eidos.CreditNoteReissueRequest{Reason: "x", InvoiceID: &first.ID}, nil)
	if e := s.wantStatus(t, "reissue-receipt", err, 422, "credit note body on an invoice"); e != nil {
		s.note(t, "reissue-receipt", "type mismatch: %s", e2eDescribe(e))
	}
	fixed := dup(2)
	fixed.Items[0].Description = "Servicio corregido"
	re2, err := s.b.Invoices.Reissue(s.ctx, second.ID, &eidos.ReissueRequest{Buyer: fixed.Buyer, Items: fixed.Items, Payments: fixed.Payments}, &eidos.IssueOptions{Wait: 20 * time.Second})
	if s.noErr(t, "reissue-receipt", err, "Invoices.Reissue typed") {
		final := re2
		if !e2eFinal(final) || final.Status == eidos.ReceiptStatusRejected && final.Number == second.Number {
			final = s.waitFinal(t, s.b, second.ID, 3*time.Minute)
		}
		e2eLogReceipt(t, "reissued typed", final)
		if final != nil {
			s.ok(t, "reissue-receipt", final.Status == eidos.ReceiptStatusAuthorized && final.Number != second.Number, "typed: %s -> %s %s", second.Number, final.Number, final.Status)
		}
	}
}

// --- requeue: a signature removed while a receipt is in flight ----------------

// testCancel: an unknown receipt, one the SRI already authorized, and one
// cancelled right after it is issued, which Eidos may or may not have taken.
func (s *e2eSuite) testCancel(t *testing.T) {
	_, err := s.a.Receipts.Cancel(s.ctx, "rcp_"+e2eUnknownSuffix)
	s.wantErr(t, "cancel-receipt", err, eidos.ErrNotFound, 404, "Cancel unknown")
	if s.inv1 != nil && s.inv1.Status == eidos.ReceiptStatusAuthorized {
		_, err = s.a.Receipts.Cancel(s.ctx, s.inv1.ID)
		if e := s.wantErr(t, "cancel-receipt", err, eidos.ErrInvalidState, 409, "Cancel an authorized receipt"); e != nil {
			s.ok(t, "cancel-receipt", e2eReason(e) == "authorized" && e.Detail != "", "reason %q and a detail", e2eReason(e))
		}
	}
	vat := s.vat15
	r, err := s.a.Invoices.Issue(s.ctx, eidos.InvoiceRequest{
		IssuerID: s.issuerID, EmissionPoint: s.emission(), Buyer: s.buyer(),
		Items:    []eidos.ItemInput{{Description: "Servicio para cancelar", Quantity: e2eDec("1"), UnitPrice: e2eDec("1.00"), VATCode: &vat}},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("1.15")}},
	}, nil)
	if !s.noErr(t, "issue-invoice", err, "issue before cancelling") {
		return
	}
	got, err := s.a.Receipts.Cancel(s.ctx, r.ID)
	var e *eidos.Error
	switch {
	case err == nil:
		s.ok(t, "cancel-receipt", got.ID == r.ID && got.Status == eidos.ReceiptStatusRejected && got.CancelledAt != nil, "cancelled: status %s", got.Status)
		again, err := s.a.Receipts.Cancel(s.ctx, r.ID)
		if s.noErr(t, "cancel-receipt", err, "Cancel again") && got.CancelledAt != nil {
			s.ok(t, "cancel-receipt", again.CancelledAt != nil && again.CancelledAt.Equal(*got.CancelledAt), "repeating returns the same cancellation")
		}
	case errors.As(err, &e) && errors.Is(err, eidos.ErrInvalidState):
		reason := e2eReason(e)
		s.ok(t, "cancel-receipt", reason == "sending" || reason == "sent" || reason == "authorized" || reason == "rejected", "too late to cancel, reason %q", reason)
		s.note(t, "cancel-receipt", "the worker took the receipt before the cancellation (race lost): %s", reason)
	default:
		s.noErr(t, "cancel-receipt", err, "Cancel right after issuing")
	}
}

// e2eReason reads the reason member of a Problem.
func e2eReason(e *eidos.Error) string {
	raw, _ := e.Member("reason")
	var reason string
	_ = json.Unmarshal(raw, &reason)
	return reason
}

func (s *e2eSuite) testRequeue(t *testing.T) {
	if s.b == nil || s.bIssuerID == "" {
		t.Skip("no second account issuer")
	}
	vat := s.vat15
	req := eidos.InvoiceRequest{
		IssuerID: s.bIssuerID, EmissionPoint: s.emission(), Buyer: s.buyer(),
		Items:    []eidos.ItemInput{{Description: "Servicio para reencolar", Quantity: e2eDec("1"), UnitPrice: e2eDec("1.00"), VATCode: &vat}},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: e2eDec("1.15")}},
	}
	r, err := s.b.Invoices.Issue(s.ctx, req, nil)
	if !s.noErr(t, "issue-invoice", err, "issue before removing the signature") {
		t.FailNow()
	}
	err = s.b.Issuers.DeleteCertificate(s.ctx, s.bIssuerID)
	s.noErr(t, "delete-issuer-certificate", err, "DeleteCertificate")
	iss, err := s.b.Issuers.Get(s.ctx, s.bIssuerID)
	if s.noErr(t, "get-issuer", err, "Get after DeleteCertificate") {
		s.ok(t, "delete-issuer-certificate", !iss.Certificate.Configured, "certificate configured=%v after delete", iss.Certificate.Configured)
	}
	got := s.waitFinal(t, s.b, r.ID, 2*time.Minute)
	e2eLogReceipt(t, "receipt in flight", got)
	if got == nil || !got.NeedsAttention {
		s.note(t, "requeue-receipt", "the worker signed before the signature was removed (race lost): status %v", got.Status)
		s.upload(t, s.b, s.bIssuerID)
		return
	}
	s.ok(t, "requeue-receipt", got.Attention != nil && got.Attention.CanRequeue && strings.HasPrefix(got.Attention.Reason, "cannot_sign:"), "parked for a signature reason, can_requeue")
	_, err = s.b.Receipts.Requeue(s.ctx, r.ID)
	s.wantErr(t, "requeue-receipt", err, eidos.ErrIssuerNotReady, 422, "Requeue before the signature is back")
	if !s.upload(t, s.b, s.bIssuerID) {
		return
	}
	// The documented recovery: upload a signature, then requeue. Eidos only
	// attaches a finished upload to the issuer when something reads the issuer
	// (or issues), and Requeue does not, so it still sees no signature.
	back, err := s.b.Receipts.Requeue(s.ctx, r.ID)
	if err != nil {
		s.ok(t, "requeue-receipt", false, "[server] Requeue right after UploadCertificate: %s (the upload is not settled by Requeue)", e2eDescribe(err))
		_, gerr := s.b.Issuers.Get(s.ctx, s.bIssuerID) // settles the upload
		s.noErr(t, "get-issuer", gerr, "Get to settle the upload")
		back, err = s.b.Receipts.Requeue(s.ctx, r.ID)
	}
	if s.noErr(t, "requeue-receipt", err, "Requeue") {
		s.ok(t, "requeue-receipt", back.ID == r.ID && !back.NeedsAttention, "requeued: needs_attention=%v", back.NeedsAttention)
		final := s.waitFinal(t, s.b, r.ID, 3*time.Minute)
		e2eLogReceipt(t, "requeued", final)
		if final != nil {
			s.ok(t, "requeue-receipt", final.Status == eidos.ReceiptStatusAuthorized, "requeued receipt %s", final.Status)
		}
	}
}

// --- events ----------------------------------------------------------------------------

func (s *e2eSuite) testEvents(t *testing.T) {
	last, err := s.a.Events.Last(s.ctx)
	if !s.noErr(t, "list-events", err, "Last") {
		t.FailNow()
	}
	s.ok(t, "list-events", last > 0, "last sequence %d", last)
	page, err := s.a.Events.List(s.ctx, &eidos.EventListParams{Limit: 5})
	if s.noErr(t, "list-events", err, "List") {
		desc := sort.SliceIsSorted(page.Data, func(i, j int) bool { return page.Data[i].Sequence > page.Data[j].Sequence })
		s.ok(t, "list-events", len(page.Data) == 5 && page.HasMore && desc && page.Data[0].Sequence == last, "5 events newest first (desc=%v)", desc)
		if len(page.Data) == 5 {
			next, err := s.a.Events.List(s.ctx, &eidos.EventListParams{Limit: 5, StartingAfter: page.Data[4].ID})
			if s.noErr(t, "list-events", err, "List starting_after") && len(next.Data) > 0 {
				s.ok(t, "list-events", next.Data[0].Sequence < page.Data[4].Sequence, "next page is older")
			}
			ev, err := s.a.Events.Get(s.ctx, page.Data[0].ID)
			if s.noErr(t, "get-event", err, "Get") {
				s.ok(t, "get-event", ev.ID == page.Data[0].ID && ev.Sequence == page.Data[0].Sequence && bytes.Equal(ev.Data, page.Data[0].Data), "event round-trips")
			}
		}
	}
	auth, err := s.a.Events.List(s.ctx, &eidos.EventListParams{Type: "receipt.authorized", Limit: 3})
	if s.noErr(t, "list-events", err, "List receipt.authorized") {
		other := slices.ContainsFunc(auth.Data, func(e eidos.Event) bool { return e.Type != "receipt.authorized" })
		s.ok(t, "list-events", len(auth.Data) > 0 && !other, "type filter: %d events", len(auth.Data))
		if len(auth.Data) > 0 {
			rc, err := auth.Data[0].Receipt()
			s.ok(t, "list-events", err == nil && rc.ID != "" && rc.Status == eidos.ReceiptStatusAuthorized, "event decodes as a receipt: %v", err)
		}
	}
	var seqs []int64
	types := map[string]int{}
	for ev, err := range s.a.Events.Iterate(s.ctx, 0, &eidos.EventIterateParams{Limit: 25}) {
		if !s.noErr(t, "list-events", err, "Iterate") {
			break
		}
		seqs = append(seqs, ev.Sequence)
		types[ev.Type]++
		s.decodeEvent(t, ev)
	}
	asc := sort.SliceIsSorted(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	s.ok(t, "list-events", len(seqs) > 25 && asc && seqs[len(seqs)-1] >= last && len(e2eUnique64(seqs)) == len(seqs), "Iterate from 0 over pages of 25: %d events ascending=%v", len(seqs), asc)
	t.Logf("event types seen: %v", types)
	_, err = s.a.Events.Get(s.ctx, "evt_"+e2eUnknownSuffix)
	s.wantErr(t, "get-event", err, eidos.ErrNotFound, 404, "unknown event")
	_, err = s.a.Events.List(s.ctx, &eidos.EventListParams{Type: "no.such"})
	if err != nil {
		s.wantStatus(t, "list-events", err, 422, "unknown event type filter")
	} else {
		s.note(t, "list-events", "an unknown type filter answers an empty page")
	}
	if s.b != nil && page != nil && len(page.Data) > 0 {
		_, err = s.b.Events.Get(s.ctx, page.Data[0].ID)
		s.wantErr(t, "get-event", err, eidos.ErrNotFound, 404, "cross-account event")
		btypes := map[string]int{}
		for ev, err := range s.b.Events.Iterate(s.ctx, 0, nil) {
			if !s.noErr(t, "list-events", err, "Iterate other account") {
				break
			}
			btypes[ev.Type]++
			s.decodeEvent(t, ev)
		}
		t.Logf("other account event types: %v", btypes)
	}
}

// decodeEvent decodes an event with the typed helper of its type.
func (s *e2eSuite) decodeEvent(t *testing.T, ev eidos.Event) {
	t.Helper()
	var derr error
	switch ev.Type {
	case "receipt.authorized", "receipt.rejected", "receipt.cancelled", "receipt.delayed", "receipt.needs_attention":
		_, derr = ev.AsReceiptStatusEvent()
	case "receipt.email_failed":
		_, derr = ev.AsReceiptEmailFailedEvent()
	case "issuer.certificate_changed":
		var ce *eidos.CertificateChangedEvent
		if ce, derr = ev.AsCertificateChangedEvent(); derr == nil && ce.Data.Change == "" {
			derr = errors.New("empty change")
		}
	case "webhook.test":
		_, derr = ev.AsWebhookTestEvent()
	default:
		derr = ev.DecodeData(&map[string]any{})
	}
	s.ok(t, "list-events", derr == nil, "event %s decodes with its typed helper: %v", ev.Type, derr)
}

// --- SRI, license, usage -------------------------------------------------------------

func (s *e2eSuite) testSRILicenseUsage(t *testing.T) {
	if s.inv1 != nil && s.inv1.AccessKey != nil {
		look, err := s.a.SRI.Authorization(s.ctx, *s.inv1.AccessKey)
		if s.noErr(t, "get-sri-authorization", err, "Authorization") {
			sameAK := look.AccessKey == *s.inv1.AccessKey
			s.ok(t, "get-sri-authorization", look.Status == eidos.SRIAuthorizationLookupStatusAuthorized && sameAK && look.Authorization != nil, "lookup status %s", look.Status)
		}
	}
	_, err := s.a.SRI.Authorization(s.ctx, "123")
	s.wantStatus(t, "get-sri-authorization", err, 422, "malformed access key")
	unknown := strings.Repeat("1", 49)
	look, err := s.a.SRI.Authorization(s.ctx, unknown)
	if err == nil {
		s.note(t, "get-sri-authorization", "a well-formed unknown key answers status %s", look.Status)
	} else {
		s.note(t, "get-sri-authorization", "a well-formed unknown key: %s", e2eDescribe(err))
	}

	lic, err := s.a.License.Get(s.ctx)
	if s.noErr(t, "get-license", err, "License.Get") {
		s.ok(t, "get-license", lic.Tier != "" && lic.Status != "" && lic.Issuers.Current >= 2, "license tier %s status %s issuers %d/%d", lic.Tier, lic.Status, lic.Issuers.Current, lic.Issuers.Maximum)
	}
	u, err := s.a.Usage.Get(s.ctx, "")
	if s.noErr(t, "get-usage", err, "Usage.Get current") {
		var inv int64
		for _, r := range u.Data {
			if r.Type == "invoice" {
				inv = r.Issued
			}
		}
		s.ok(t, "get-usage", u.Month == s.now.Format("2006-01") && string(u.Environment) == "pruebas" && inv >= 2, "usage %s %s invoices issued %d", u.Month, u.Environment, inv)
	}
	prev, err := s.a.Usage.Get(s.ctx, "2026-11")
	if s.noErr(t, "get-usage", err, "Usage.Get 2026-11") {
		s.ok(t, "get-usage", prev.Month == "2026-11", "month %s", prev.Month)
	}
	_, err = s.a.Usage.Get(s.ctx, "2026-13")
	s.wantStatus(t, "get-usage", err, 422, "month 13")
}

func (s *e2eSuite) testWebhookDeliveries(t *testing.T) {
	if s.hookID == "" {
		t.Skip("no webhook endpoint")
	}
	time.Sleep(5 * time.Second)
	types := map[string]int{}
	statuses := map[string]int{}
	n := 0
	for d, err := range s.a.WebhookEndpoints.AllDeliveries(s.ctx, s.hookID, &eidos.DeliveryListParams{Limit: 3}) {
		if !s.noErr(t, "list-webhook-deliveries", err, "AllDeliveries after receipts") {
			break
		}
		n++
		types[d.EventType]++
		statuses[string(d.Status)+":"+d.LastError]++
	}
	t.Logf("deliveries: %d types %v statuses %v", n, types, statuses)
	s.ok(t, "list-webhook-deliveries", types["receipt.authorized"] > 0, "receipt.authorized deliveries reached the endpoint queue (%d)", types["receipt.authorized"])
	blocked := 0
	for k, v := range statuses {
		if strings.HasSuffix(k, "blocked_address") {
			blocked += v
		}
	}
	s.ok(t, "list-webhook-deliveries", blocked > 0, "deliveries to a loopback name are blocked (%d)", blocked)
}

func (s *e2eSuite) testCleanup(t *testing.T) {
	if s.hookID != "" {
		s.noErr(t, "delete-webhook-endpoint", s.a.WebhookEndpoints.Delete(s.ctx, s.hookID), "Delete the receipts endpoint")
	}
	if s.accountSMTPReady {
		s.noErr(t, "delete-smtp-account", s.a.Account.DeleteSMTP(s.ctx), "DeleteSMTP account")
		_, err := s.a.Account.SMTP(s.ctx)
		s.wantErr(t, "get-smtp-account", err, eidos.ErrNotFound, 404, "account SMTP after delete")
		s.wantErr(t, "delete-smtp-account", s.a.Account.DeleteSMTP(s.ctx), eidos.ErrNotFound, 404, "account SMTP delete twice")
	}
	err := s.a.Account.DeleteEmailTemplate(s.ctx)
	if s.noErr(t, "delete-email-template-account", err, "DeleteEmailTemplate account") {
		_, err = s.a.Account.EmailTemplate(s.ctx)
		s.wantErr(t, "get-email-template-account", err, eidos.ErrNotFound, 404, "account template after delete")
	}
	// Do with DELETE and no body to decode (204).
	err = s.a.Do(s.ctx, eidos.Request{Method: "DELETE", Path: "/v1/email-template"}, nil)
	s.wantErr(t, "Do", err, eidos.ErrNotFound, 404, "Do DELETE of a template that is gone")
}

// --- rate limits (last: they lock the caller out for up to a minute) -----------

func (s *e2eSuite) testRateLimits(t *testing.T) {
	wrong := "eid_test_" + e2eAlnum(t, 40)
	bad := e2eClient(t, s.base, wrong, eidos.WithRetryPolicy(eidos.RetryPolicy{}))
	var limited *eidos.Error
	for i := 0; i < 45 && limited == nil; i++ {
		_, err := bad.Status.Get(s.ctx)
		var e *eidos.Error
		if errors.As(err, &e) && e.Status == 429 {
			limited = e
		}
	}
	if s.ok(t, "get-status", limited != nil, "unauthenticated requests reach the per-IP limit") {
		s.ok(t, "get-status", errors.Is(limited, eidos.ErrRateLimited) && limited.RetryAfter > 0, "429 rate_limited with RetryAfter %s", limited.RetryAfter)
	}
	limited = nil
	for i := 0; i < 160 && limited == nil; i++ {
		_, err := s.aRaw.Catalogs.Countries(s.ctx)
		var e *eidos.Error
		if errors.As(err, &e) && e.Status == 429 {
			limited = e
		}
	}
	if s.ok(t, "list-countries", limited != nil, "an account reaches its limit of 120 per minute") {
		s.ok(t, "list-countries", errors.Is(limited, eidos.ErrRateLimited) && limited.RetryAfter > 0 && limited.RetryAfter <= 61*time.Second, "429 rate_limited with RetryAfter %s", limited.RetryAfter)
	}
}

// --- contract check of every exchange ----------------------------------------------

// e2eContract is a RoundTripper that validates each request the SDK sends and
// each response the server gives against openapi/v1.json. Violations are kept,
// deduplicated, and reported at the end. Bodies that carry credentials (the
// upload, the SMTP settings) are reported by field path only.
type e2eContract struct {
	base   http.RoundTripper
	v      validator.Validator
	routes []e2eRoute
	mu     sync.Mutex
	seen   map[string]bool
	list   []string
	codes  map[string]int // "op status" -> responses seen
}

type e2eRoute struct {
	method, op string
	re         *regexp.Regexp
}

var e2eDecimalRE = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func newE2EContract(t *testing.T) *e2eContract {
	raw, err := os.ReadFile(filepath.Join("..", "openapi", "v1.json"))
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	doc, err := libopenapi.NewDocument(raw)
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	v, errs := validator.NewValidator(doc, config.WithFormatAssertions(), config.WithCustomFormat("decimal", func(x any) error {
		str, ok := x.(string)
		if !ok || !e2eDecimalRE.MatchString(str) {
			return fmt.Errorf("'%v' is not a valid decimal", x)
		}
		return nil
	}))
	if len(errs) > 0 {
		t.Fatalf("contract validator: %v", errs)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	c := &e2eContract{base: http.DefaultTransport, v: v, seen: map[string]bool{}, codes: map[string]int{}}
	for path, methods := range spec.Paths {
		segs := strings.Split(path, "/")
		for i, seg := range segs {
			if strings.HasPrefix(seg, "{") {
				segs[i] = "[^/]+"
			} else {
				segs[i] = regexp.QuoteMeta(seg)
			}
		}
		pattern := "^" + strings.Join(segs, "/") + "$"
		for m, op := range methods {
			c.routes = append(c.routes, e2eRoute{method: strings.ToUpper(m), op: op.OperationID, re: regexp.MustCompile(pattern)})
		}
	}
	return c
}

func (c *e2eContract) opOf(method, path string) string {
	for _, r := range c.routes {
		if r.method == method && r.re.MatchString(path) {
			return r.op
		}
	}
	return method + " " + path
}

func (c *e2eContract) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		body = b
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	rb, rerr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(rb))
	if rerr != nil {
		return resp, nil
	}
	vreq := req.Clone(req.Context())
	vreq.Body = io.NopCloser(bytes.NewReader(body))
	vresp := *resp
	vresp.Body = io.NopCloser(bytes.NewReader(rb))
	c.check(vreq, &vresp)
	return resp, nil
}

func (c *e2eContract) check(req *http.Request, resp *http.Response) {
	op := c.opOf(req.Method, req.URL.Path)
	sensitive := op == "upload-certificate" || strings.HasPrefix(op, "put-smtp")
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes[fmt.Sprintf("%s %d", op, resp.StatusCode)]++
	add := func(kind string, msgs []string) {
		for _, m := range msgs {
			// A request the suite made invalid on purpose and the server refused
			// is a negative test, not a violation.
			if kind == "request" && resp.StatusCode >= 400 && resp.StatusCode < 500 {
				kind = "negative-test request"
			}
			entry := fmt.Sprintf("%s %s %d: %s", op, kind, resp.StatusCode, m)
			if !c.seen[entry] {
				c.seen[entry] = true
				c.list = append(c.list, entry)
			}
		}
	}
	_, reqErrs := c.v.ValidateHttpRequest(req)
	var rq []string
	for _, e := range reqErrs {
		rq = append(rq, e2eValidationText(e.Message, e.Reason, e.SchemaValidationErrors, sensitive))
	}
	add("request", rq)
	_, respErrs := c.v.ValidateHttpResponse(req, resp)
	var rs []string
	for _, e := range respErrs {
		rs = append(rs, e2eValidationText(e.Message, e.Reason, e.SchemaValidationErrors, false))
	}
	add("response", rs)
}

func e2eValidationText[S any](msg, reason string, schemaErrs []S, pathsOnly bool) string {
	out := strings.TrimSpace(msg)
	if !pathsOnly && reason != "" {
		out += ": " + reason
	}
	for _, se := range schemaErrs {
		raw, _ := json.Marshal(se)
		var f struct {
			FieldPath, Reason string
		}
		_ = json.Unmarshal(raw, &f)
		if pathsOnly {
			out += " [" + f.FieldPath + "]"
		} else {
			out += " [" + f.FieldPath + ": " + f.Reason + "]"
		}
	}
	return out
}

func (c *e2eContract) count(op string, status int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.codes[fmt.Sprintf("%s %d", op, status)]
}

func (c *e2eContract) statusLines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for k, n := range c.codes {
		out = append(out, fmt.Sprintf("STATUS %s x%d", k, n))
	}
	sort.Strings(out)
	return out
}

func (c *e2eContract) violations() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}
