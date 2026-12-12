# Laravel Go WhatsApp

[![Release](https://img.shields.io/github/v/release/jeffersongoncalves/laravel-go-whatsapp?style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-whatsapp/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/jeffersongoncalves/laravel-go-whatsapp/tests.yml?branch=main&label=tests&style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-whatsapp/actions/workflows/tests.yml)
[![License](https://img.shields.io/github/license/jeffersongoncalves/laravel-go-whatsapp?style=flat-square)](LICENSE.md)

WhatsApp messages from a [Laravel for Go](https://go.laravel.com) app through the [Evolution API](https://doc.evolution-api.com), and sign-in codes sent there: the code is hashed in the session, expires, works once, and sends are rate limited.

It replaces [wallacemartinss/filament-whatsapp-conector](https://github.com/wallacemartinss/filament-whatsapp-conector) (the Evolution API client) and the code logic of [jeffersongoncalves/filament-multifactor-whatsapp](https://github.com/jeffersongoncalves/filament-multifactor-whatsapp).

> Laravel for Go is in beta (0.x). This module follows it and may break with it until 1.0.

## Installation

```bash
go get github.com/jeffersongoncalves/laravel-go-whatsapp
```

```go
import "github.com/jeffersongoncalves/laravel-go-whatsapp"

laravel.Options{
	Packages: []laravel.Package{whatsapp.New()},
}
```

| Env | Default | |
|---|---|---|
| `EVOLUTION_API_URL` | | Evolution API server |
| `EVOLUTION_API_KEY` | | sent as the `apikey` header |
| `EVOLUTION_API_INSTANCE` | | the connected WhatsApp instance |
| `WHATSAPP_CODE_EXPIRY_MINUTES` | `4` | how long a sign-in code works |

`Config` also sets `MaxSends` (codes per user per minute, default 2), the `Message` text and `GenerateCode` (6 random digits).

## Usage

```go
wa := whatsapp.From(ctx)
err := wa.SendText(ctx, "+55 (11) 99999-0000", "Your order shipped") // digits are kept: 5511999990000
state, err := wa.State(ctx)                                           // open, connecting, close
```

### Sign-in codes

The routes need a session (web routes have one).

```go
// after the password step
sent, err := wa.SendCode(r, user.AuthIdentifier(), user.Phone) // false: too many sends this minute

// the code form
if wa.VerifyCode(r, r.PostFormValue("code")) {
	// signed in
}
```

`SendCode` keeps the code's hash and expiry in the session and sends "Your sign-in code is: 123456. This code will expire in 4 minutes." `VerifyCode` accepts it once, before it expires. If the API call fails the pending code is dropped and the error returned.

## Errors

`ErrNotConfigured` when the URL, key or instance is missing; an Evolution API answer of 4xx/5xx comes back as an `error` with its status and body.

## Testing

```bash
go test ./...
```

## License

MIT. See [LICENSE.md](LICENSE.md).
