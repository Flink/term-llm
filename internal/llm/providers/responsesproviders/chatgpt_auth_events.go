package responsesproviders

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/oauth"
)

// LoginChatGPT signs in without prompting or opening a browser. When device
// login is unavailable, it hands off the browser URL once the listener is ready.
func LoginChatGPT(ctx context.Context, device func(DeviceCodeEvent) error, browser func(string) error) error {
	return loginChatGPT(ctx, device, browser, oauth.RequestChatGPTDeviceCode, oauth.AuthenticateChatGPTDevice, oauth.AuthenticateChatGPTWithBrowser)
}

func loginChatGPT(ctx context.Context, device func(DeviceCodeEvent) error, browser func(string) error,
	request func(context.Context) (*oauth.ChatGPTDeviceCode, error),
	authorize func(context.Context, *oauth.ChatGPTDeviceCode) (*oauth.ChatGPTCredentials, error),
	browserAuth func(context.Context, func(string) error) (*oauth.ChatGPTCredentials, error),
) error {
	code, err := request(ctx)
	var creds *oauth.ChatGPTCredentials
	switch {
	case errors.Is(err, oauth.ErrChatGPTDeviceCodeNotEnabled):
		if err := ctx.Err(); err != nil {
			return err
		}
		creds, err = browserAuth(ctx, browser)
	case err == nil:
		creds, err = authorizeChatGPTDevice(ctx, code, device, authorize)
	}
	if err != nil {
		return err
	}
	if creds == nil || creds.AccessToken == "" || creds.RefreshToken == "" || creds.ExpiresAt <= time.Now().Unix() {
		return errors.New("invalid ChatGPT OAuth credentials")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = saveChatGPTLogin(creds)
	return err
}

func authorizeChatGPTDevice(ctx context.Context, dc *oauth.ChatGPTDeviceCode, emit func(DeviceCodeEvent) error,
	authorize func(context.Context, *oauth.ChatGPTDeviceCode) (*oauth.ChatGPTCredentials, error),
) (*oauth.ChatGPTCredentials, error) {
	if dc == nil || len(dc.UserCode) == 0 || len(dc.UserCode) > 128 || strings.ContainsFunc(dc.UserCode, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) {
		return nil, errors.New("invalid ChatGPT user code")
	}
	if err := emit(DeviceCodeEvent{VerificationURL: dc.VerificationURL, UserCode: dc.UserCode}); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return authorize(ctx, dc)
}
