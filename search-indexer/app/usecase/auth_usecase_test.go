package usecase

import (
	"context"
	"errors"
	"testing"

	"search-indexer/port"
)

type stubAuthHub struct {
	info *port.TokenIntrospection
	err  error
}

func (s stubAuthHub) IntrospectToken(context.Context, string) (*port.TokenIntrospection, error) {
	return s.info, s.err
}

func TestAuthUsecase_VerifyUserToken(t *testing.T) {
	const userID = "user-1"
	hubDown := errors.New("auth-hub unavailable")

	tests := []struct {
		name    string
		hub     stubAuthHub
		wantErr bool
	}{
		{name: "active token of the same user", hub: stubAuthHub{info: &port.TokenIntrospection{Active: true, Sub: userID}}},
		{name: "revoked token of the same user", hub: stubAuthHub{info: &port.TokenIntrospection{Active: false, Sub: userID}}, wantErr: true},
		{name: "active token of another user", hub: stubAuthHub{info: &port.TokenIntrospection{Active: true, Sub: "user-2"}}, wantErr: true},
		{name: "auth-hub cannot answer", hub: stubAuthHub{err: hubDown}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := NewAuthUsecase(tt.hub).VerifyUserToken(context.Background(), "token", userID)
			if (err != nil) != tt.wantErr {
				t.Fatalf("VerifyUserToken() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.hub.err != nil && !errors.Is(err, tt.hub.err) {
				t.Errorf("VerifyUserToken() error = %v, want it to carry %v", err, tt.hub.err)
			}
		})
	}
}
