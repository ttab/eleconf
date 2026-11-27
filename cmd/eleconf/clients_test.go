package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ttab/clitools"
)

// fakeTokens stands in for clitools' configuration handler: it answers
// the tokens in order, one per call, the last one for every call after.
type fakeTokens struct {
	tokens []clitools.AccessToken
	err    error
	calls  int
	saves  int
}

func (f *fakeTokens) GetAccessToken(
	_ context.Context, _ []string,
) (clitools.AccessToken, error) {
	f.calls++

	if f.err != nil {
		return clitools.AccessToken{}, f.err
	}

	i := min(f.calls, len(f.tokens)) - 1

	return f.tokens[i], nil
}

func (f *fakeTokens) Save() error {
	f.saves++

	return nil
}

func TestSignedInTokenSourceAsksForEveryRequest(t *testing.T) {
	first := time.Now().Add(6 * time.Minute)
	second := time.Now().Add(time.Hour)

	tokens := &fakeTokens{tokens: []clitools.AccessToken{
		{Token: "first", Expires: first},
		{Token: "first", Expires: first},
		{Token: "second", Expires: second},
	}}

	ts := newSignedInTokenSource(
		t.Context(), tokens, []string{"env_admin"}, "configuration")

	for i, want := range []struct {
		token  string
		expiry time.Time
		saves  int
	}{
		{"first", first, 1},
		// The same token again is not saved again.
		{"first", first, 1},
		// clitools signed in again, as it does when the cached
		// token has five minutes or less left: the new token is
		// used and saved.
		{"second", second, 2},
	} {
		got, err := ts.Token()
		if err != nil {
			t.Fatalf("token %d: %v", i, err)
		}

		if got.AccessToken != want.token {
			t.Errorf("token %d: got %q, want %q",
				i, got.AccessToken, want.token)
		}

		if !got.Expiry.Equal(want.expiry) {
			t.Errorf("token %d: expiry %v, want %v",
				i, got.Expiry, want.expiry)
		}

		if tokens.saves != want.saves {
			t.Errorf("token %d: %d saves, want %d",
				i, tokens.saves, want.saves)
		}
	}

	if tokens.calls != 3 {
		t.Errorf("clitools was asked %d times, want 3", tokens.calls)
	}
}

func TestSignedInTokenSourceFails(t *testing.T) {
	cause := errors.New("the browser flow was abandoned")
	tokens := &fakeTokens{err: cause}

	ts := newSignedInTokenSource(
		t.Context(), tokens, []string{"env_admin"}, "configuration")

	_, err := ts.Token()
	if !errors.Is(err, cause) {
		t.Fatalf("got %v, want %v", err, cause)
	}

	if tokens.saves != 0 {
		t.Errorf("%d saves after a failure, want none", tokens.saves)
	}
}
