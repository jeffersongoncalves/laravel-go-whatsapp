// Package whatsapp sends WhatsApp messages from a Laravel for Go app through the Evolution API,
// and signs users in with one-time codes sent there: the code is hashed in the session, expires,
// and is single use, and sends are rate limited.
//
// It replaces wallacemartinss/filament-whatsapp-conector (the Evolution API client) and the code
// logic of jeffersongoncalves/filament-multifactor-whatsapp.
package whatsapp

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/hash"
	"go.laravel.com/httpclient"
	"go.laravel.com/rate"
	"go.laravel.com/web"
)

// Config is the Evolution API connection and the code settings.
type Config struct {
	URL      string // EVOLUTION_API_URL, the Evolution API server
	APIKey   string // EVOLUTION_API_KEY, sent as the apikey header
	Instance string // EVOLUTION_API_INSTANCE, the connected WhatsApp instance
	Timeout  time.Duration

	CodeExpiry time.Duration // WHATSAPP_CODE_EXPIRY_MINUTES, default 4 minutes
	// MaxSends is how many codes a user may be sent per minute (default 2, like PHP).
	MaxSends int
	// Message builds the code message, default English like PHP.
	Message func(code string, expiry time.Duration) string
	// GenerateCode makes a code, default 6 random digits.
	GenerateCode func() string
}

// DefaultConfig returns 4-minute codes, 2 sends a minute and a 10s API timeout.
func DefaultConfig() Config {
	return Config{Timeout: 10 * time.Second, CodeExpiry: 4 * time.Minute, MaxSends: 2, Message: DefaultMessage, GenerateCode: SixDigits}
}

// DefaultMessage is "Your sign-in code is: 123456. This code will expire in 4 minutes."
func DefaultMessage(code string, expiry time.Duration) string {
	minutes := int(expiry.Minutes())
	if minutes <= 1 {
		return fmt.Sprintf("Your sign-in code is: %s. This code will expire in a minute.", code)
	}
	return fmt.Sprintf("Your sign-in code is: %s. This code will expire in %d minutes.", code, minutes)
}

// SixDigits returns a random code from 000000 to 999999.
func SixDigits() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return fmt.Sprintf("%06d", n.Int64())
}

// Package installs the configuration.
type Package struct {
	configure []func(cfg *Config)
	config    Config
}

// New returns the package; configure runs after the environment is read.
func New(configure ...func(cfg *Config)) *Package { return &Package{configure: configure} }

func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := DefaultConfig()
	cfg.URL = env.String("EVOLUTION_API_URL", "")
	cfg.APIKey = env.String("EVOLUTION_API_KEY", "")
	cfg.Instance = env.String("EVOLUTION_API_INSTANCE", "")
	cfg.CodeExpiry = time.Duration(env.Int("WHATSAPP_CODE_EXPIRY_MINUTES", 4)) * time.Minute
	for _, c := range p.configure {
		c(&cfg)
	}
	p.config = cfg
	app.Services(p)
	return nil
}

// From returns the registered package.
func From(ctx context.Context) *Package { return laravel.ServicesOf[*Package](ctx) }

// Config returns the configuration in use.
func (p *Package) Config() Config { return p.config }

// ErrNotConfigured is returned when the Evolution API URL, key or instance is missing.
var ErrNotConfigured = errors.New("whatsapp: EVOLUTION_API_URL, EVOLUTION_API_KEY and EVOLUTION_API_INSTANCE are required")

func (p *Package) client() (*httpclient.Client, error) {
	c := p.config
	if c.URL == "" || c.APIKey == "" || c.Instance == "" {
		return nil, ErrNotConfigured
	}
	return httpclient.BaseURL(strings.TrimRight(c.URL, "/")).Header("apikey", c.APIKey).AcceptJSON().Timeout(cmp.Or(c.Timeout, 10*time.Second)), nil
}

// Number keeps the digits of a phone number: "+55 (11) 99999-0000" → "5511999990000".
func Number(phone string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
}

// SendText sends a text message to a phone number (digits with country code).
func (p *Package) SendText(ctx context.Context, phone, text string) error {
	c, err := p.client()
	if err != nil {
		return err
	}
	number := Number(phone)
	if number == "" {
		return fmt.Errorf("whatsapp: phone %q has no digits", phone)
	}
	res, err := c.JSON(map[string]string{"number": number, "text": text}).
		Post(ctx, "/message/sendText/"+url.PathEscape(p.config.Instance))
	if err != nil {
		return err
	}
	if res.Failed() {
		return fmt.Errorf("whatsapp: Evolution API answered %d: %s", res.Status, res.Text())
	}
	return nil
}

// State returns the instance connection state: open, connecting or close.
func (p *Package) State(ctx context.Context) (string, error) {
	c, err := p.client()
	if err != nil {
		return "", err
	}
	type answer struct {
		Instance struct {
			State string `json:"state"`
		} `json:"instance"`
	}
	res, err := c.Get(ctx, "/instance/connectionState/"+url.PathEscape(p.config.Instance))
	if err != nil {
		return "", err
	}
	if err := res.EnsureSuccessful(); err != nil {
		return "", err
	}
	a, err := res.JSON[answer]()
	return a.Instance.State, err
}

// Session keys of the pending code.
const (
	sessionCode    = "whatsapp_authentication_code"
	sessionExpires = "whatsapp_authentication_code_expires_at"
)

// SendCode sends a new sign-in code to phone and keeps its hash in the session, for the user
// userID (the rate-limit key). It returns false, without sending, when the user was already sent
// Config.MaxSends codes this minute.
func (p *Package) SendCode(r *web.Request, userID, phone string) (bool, error) {
	_, err := rate.Attempt(r, "whatsapp_authentication."+userID, rate.PerMinute(max(p.config.MaxSends, 1)))
	var tooMany *rate.TooManyAttemptsError
	if errors.As(err, &tooMany) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	code := p.config.GenerateCode()
	hashed, err := hash.Make(r, code)
	if err != nil {
		return false, err
	}
	s := r.Session()
	s.Put(sessionCode, hashed)
	s.Put(sessionExpires, date.Now(r).Add(p.config.CodeExpiry).Unix())
	if err := p.SendText(r, phone, p.config.Message(code, p.config.CodeExpiry)); err != nil {
		s.Forget(sessionCode, sessionExpires)
		return false, err
	}
	return true, nil
}

// VerifyCode checks a code against the pending one. A match ends the pending code, so a code
// works once.
func (p *Package) VerifyCode(r *web.Request, code string) bool {
	s := r.Session()
	hashed, _ := s.Get(sessionCode).(string)
	expires, ok := s.Get(sessionExpires).(float64) // JSON numbers come back as float64
	if hashed == "" || !ok || date.Now(r).Unix() > int64(expires) || !hash.Check(strings.TrimSpace(code), hashed) {
		return false
	}
	s.Forget(sessionCode, sessionExpires)
	return true
}
