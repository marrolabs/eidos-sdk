package eidos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// DefaultBaseURL is the production API address; the key decides test or live.
const DefaultBaseURL = "https://api.eidos.marrolabs.com"

const defaultTimeout = 30 * time.Second

const maxKeyLength = 128

// ModeOf reports the mode of a well-formed API key: ModeTest or ModeLive, the
// same Mode the API's resources and events carry.
func ModeOf(apiKey string) (Mode, bool) {
	if len(apiKey) > maxKeyLength {
		return "", false
	}
	var rest string
	var mode Mode
	switch {
	case strings.HasPrefix(apiKey, "eid_test_"):
		mode, rest = ModeTest, strings.TrimPrefix(apiKey, "eid_test_")
	case strings.HasPrefix(apiKey, "eid_live_"):
		mode, rest = ModeLive, strings.TrimPrefix(apiKey, "eid_live_")
	default:
		return "", false
	}
	if rest == "" || strings.ContainsFunc(rest, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_')
	}) {
		return "", false
	}
	return mode, true
}

// Client talks to the Eidos API. It is safe for concurrent use. It never shows
// its API key: printing it, logging it or marshaling it gives only the mode.
type Client struct {
	gen     *gen.Client
	d       *doer
	mode    Mode // "" when the key comes from a function
	baseURL *url.URL
	http    *http.Client
	timeout time.Duration
	agent   string
	retry   RetryPolicy
	sleep   func(ctx context.Context, d time.Duration) error
	jitter  func(max time.Duration) time.Duration

	// Services, one per resource of the API.
	Receipts            *ReceiptsService
	Invoices            *InvoicesService
	CreditNotes         *CreditNotesService
	DebitNotes          *DebitNotesService
	Withholdings        *WithholdingsService
	DeliveryGuides      *DeliveryGuidesService
	PurchaseSettlements *PurchaseSettlementsService
	Issuers             *IssuersService
	Account             *AccountService
	WebhookEndpoints    *WebhookEndpointsService
	Catalogs            *CatalogsService
	Identifications     *IdentificationsService
	SRI                 *SRIService
	License             *LicenseService
	Usage               *UsageService
	Status              *StatusService
	Events              *EventsService
}

// NewClient builds a client; exactly one of WithAPIKey and WithAPIKeyFunc is required.
func NewClient(opts ...Option) (*Client, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.hasKey == cfg.hasKeyFunc {
		if cfg.hasKey {
			return nil, invalid("WithAPIKey y WithAPIKeyFunc son excluyentes")
		}
		return nil, invalid("falta la clave de API (WithAPIKey o WithAPIKeyFunc)")
	}
	c := &Client{}
	var keyFn func(context.Context) (string, error)
	if cfg.hasKey {
		mode, ok := ModeOf(cfg.apiKey)
		if !ok {
			return nil, errBadKey()
		}
		c.mode = mode
		key := cfg.apiKey
		keyFn = func(context.Context) (string, error) { return key, nil }
	} else {
		if cfg.keyFunc == nil {
			return nil, invalid("WithAPIKeyFunc recibió una función nula")
		}
		keyFn = cfg.keyFunc
	}

	base := DefaultBaseURL
	if cfg.hasBaseURL {
		base = cfg.baseURL
	}
	u, err := parseBaseURL(base)
	if err != nil {
		return nil, err
	}
	c.baseURL = u

	c.timeout = defaultTimeout
	if cfg.hasTimeout {
		if cfg.timeout <= 0 {
			return nil, invalid("WithTimeout exige una duración positiva")
		}
		c.timeout = cfg.timeout
	}

	c.agent = fmt.Sprintf("eidos-sdk-go/%s go/%s", Version, runtime.Version())
	if cfg.hasUA {
		if !validProduct(cfg.userAgent) {
			return nil, invalid("el producto del User-Agent debe ser ASCII visible, sin espacios y de hasta 64 caracteres")
		}
		c.agent += " " + cfg.userAgent
	}

	if cfg.hasHTTPCli {
		if cfg.httpClient == nil {
			return nil, invalid("WithHTTPClient recibió un cliente nulo")
		}
		c.http = copyHTTPClient(cfg.httpClient)
	} else {
		c.http = copyHTTPClient(&http.Client{})
	}
	c.retry = DefaultRetryPolicy()
	if cfg.hasRetry {
		rp, err := cfg.retry.normalized()
		if err != nil {
			return nil, err
		}
		c.retry = rp
	}
	c.sleep, c.jitter = defaultSleep, defaultJitter
	c.rebuild(keyFn)
	return c, nil
}

// rebuild creates the doer and the generated client around keyFn.
func (c *Client) rebuild(keyFn func(context.Context) (string, error)) {
	c.d = &doer{key: keyFn, base: c.baseURL, http: c.http, timeout: c.timeout, agent: c.agent, c: c}
	g, err := gen.NewClient(c.baseURL.String(), gen.WithHTTPClient(c.d))
	if err != nil { // the URL was parsed already
		panic("eidos: " + err.Error())
	}
	c.gen = g
	c.initServices()
}

// WithAPIKey returns a client like c that uses another key and shares its HTTP
// client; c keeps its own key.
func (c *Client) WithAPIKey(key string) (*Client, error) {
	mode, ok := ModeOf(key)
	if !ok {
		return nil, errBadKey()
	}
	n := *c
	n.mode = mode
	n.rebuild(func(context.Context) (string, error) { return key, nil })
	return &n, nil
}

func errBadKey() error {
	return invalid("la clave de API debe empezar con eid_test_ o eid_live_, seguir con letras, dígitos o _ y tener hasta %d caracteres", maxKeyLength)
}

func parseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return nil, invalid("la URL base no es válida")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, invalid("la URL base no admite usuario, ruta, consulta ni fragmento")
	}
	switch u.Scheme {
	case "https":
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "::1", "localhost":
		default:
			return nil, invalid("la URL base con http solo vale para 127.0.0.1, [::1] y localhost")
		}
	default:
		return nil, invalid("la URL base debe ser https")
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// String returns "eidos.Client{mode: test}"; the key is never shown.
func (c Client) String() string {
	m := string(c.mode)
	if m == "" {
		m = "dynamic"
	}
	return "eidos.Client{mode: " + m + "}"
}

// GoString is String, for %#v.
func (c Client) GoString() string { return c.String() }

// Format makes every verb print String.
func (c Client) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, c.String()) }

// LogValue keeps the client's data out of slog records.
func (c Client) LogValue() slog.Value { return slog.StringValue(c.String()) }

// MarshalJSON writes String as a JSON string, so a client that ends up in a
// marshaled value shows its mode only.
func (c Client) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }
