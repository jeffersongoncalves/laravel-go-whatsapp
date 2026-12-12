package whatsapp_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/jeffersongoncalves/laravel-go-whatsapp"
)

var env = map[string]string{
	"EVOLUTION_API_URL":      "https://evo.example.com/",
	"EVOLUTION_API_KEY":      "key",
	"EVOLUTION_API_INSTANCE": "main",
}

func newApp(t *testing.T, values map[string]string) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{whatsapp.New(func(c *whatsapp.Config) { c.GenerateCode = func() string { return "123456" } })},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/send", func(r *web.Request) *web.Response {
				sent, err := whatsapp.From(r).SendCode(r, "7", r.URL.Query().Get("phone"))
				if err != nil {
					return web.Fail(err)
				}
				return web.Text(strconv.FormatBool(sent))
			})
			route.Get("/verify", func(r *web.Request) *web.Response {
				return web.Text(strconv.FormatBool(whatsapp.From(r).VerifyCode(r, r.URL.Query().Get("code"))))
			})
		}},
	}, laraveltest.Env(values))
}

func TestSendTextAndState(t *testing.T) {
	client := newApp(t, env)
	fake := httpclienttest.New(client).
		Respond("evo.example.com/message/sendText/main", httpclienttest.JSON(map[string]string{"status": "PENDING"})).
		Respond("evo.example.com/instance/connectionState/main", httpclienttest.JSON(map[string]any{"instance": map[string]string{"state": "open"}}))
	ctx := client.Context()
	wa := whatsapp.From(ctx)

	if err := wa.SendText(ctx, "+55 (11) 99999-0000", "hi"); err != nil {
		t.Fatal(err)
	}
	fake.AssertSent(func(r *httpclienttest.Request) bool {
		var body map[string]string
		_ = json.Unmarshal(r.Body, &body)
		return r.Method == "POST" && r.HasHeader("apikey", "key") && body["number"] == "5511999990000" && body["text"] == "hi"
	})
	if state, err := wa.State(ctx); err != nil || state != "open" {
		t.Fatalf("state = %q, %v", state, err)
	}
	if err := wa.SendText(ctx, "abc", "hi"); err == nil {
		t.Fatal("phone without digits accepted")
	}
}

func TestNotConfiguredAndAPIError(t *testing.T) {
	client := newApp(t, map[string]string{})
	if err := whatsapp.From(client.Context()).SendText(client.Context(), "1", "x"); !errors.Is(err, whatsapp.ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
	client = newApp(t, env)
	httpclienttest.New(client).Respond("evo.example.com/*", httpclienttest.JSON(map[string]string{"error": "x"}).WithStatus(400))
	if err := whatsapp.From(client.Context()).SendText(client.Context(), "1", "x"); err == nil {
		t.Fatal("400 accepted")
	}
}

func TestCodeFlow(t *testing.T) {
	client := newApp(t, env)
	fake := httpclienttest.New(client).Respond("evo.example.com/*", httpclienttest.JSON(map[string]string{}))

	client.Get("/send?phone=5511999990000").AssertOK().AssertSee("true")
	fake.AssertSent(func(r *httpclienttest.Request) bool {
		var body map[string]string
		_ = json.Unmarshal(r.Body, &body)
		return body["text"] == "Your sign-in code is: 123456. This code will expire in 4 minutes."
	})
	client.Get("/verify?code=000000").AssertSee("false")
	client.Get("/verify?code=123456").AssertSee("true")
	client.Get("/verify?code=123456").AssertSee("false") // single use

	// A second send this minute is allowed, a third is not.
	client.Get("/send?phone=5511999990000").AssertSee("true")
	client.Get("/send?phone=5511999990000").AssertSee("false")

	// Expired codes are refused.
	client.Travel(5 * time.Minute)
	client.Get("/verify?code=123456").AssertSee("false")
}
