package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ServicePolicy defines the allowed RPC methods, event types, and scope constraints
// for a single microservice principal.
type ServicePolicy struct {
	Name                   string          `json:"name"`
	AllowedMethods         map[string]bool `json:"-"`
	AllowedEvents          map[string]bool `json:"-"`
	RequireUserToken       bool            `json:"require_user_token"`
	UserTokenExemptMethods map[string]bool `json:"-"`
	UserTokenExemptEvents  map[string]bool `json:"-"`
	// AllowSystemScope declares residual authority for data-plane replication and
	// background projector maintenance. These scopes are intentionally privileged
	// and MUST NOT be claimed as end-user bindings.
	AllowSystemScope bool `json:"allow_system_scope"`

	RawAllowedMethods         []string `json:"allowed_methods"`
	RawAllowedEvents          []string `json:"allowed_events"`
	RawUserTokenExemptMethods []string `json:"user_token_exempt_methods,omitempty"`
	RawUserTokenExemptEvents  []string `json:"user_token_exempt_events,omitempty"`
}

// AuthPolicy holds the complete set of per-service capability policies.
type AuthPolicy struct {
	Version  int             `json:"version"`
	Services []ServicePolicy `json:"services"`
}

// FindServiceByName looks up a service policy by its unique name.
func (p *AuthPolicy) FindServiceByName(name string) *ServicePolicy {
	for i := range p.Services {
		if p.Services[i].Name == name {
			return &p.Services[i]
		}
	}
	return nil
}

// RequiresUserToken reports whether any configured service principal requires user-token delegation.
func (p *AuthPolicy) RequiresUserToken() bool {
	if p == nil {
		return false
	}
	for i := range p.Services {
		if p.Services[i].RequireUserToken {
			return true
		}
	}
	return false
}

func LoadPolicyFile(path string) (*AuthPolicy, error) {
	data, err := readSecretFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policy file %s: %w", path, err)
	}

	var pol AuthPolicy
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pol); err != nil {
		return nil, fmt.Errorf("parse policy file %s: %w", path, err)
	}

	if len(pol.Services) == 0 {
		return nil, fmt.Errorf("policy file %s contains no services", path)
	}

	seenServices := make(map[string]bool, len(pol.Services))

	for i := range pol.Services {
		svc := &pol.Services[i]
		name := strings.TrimSpace(svc.Name)
		if name == "" {
			return nil, fmt.Errorf("policy validation failed: service at index %d has empty name", i)
		}
		if seenServices[name] {
			return nil, fmt.Errorf("policy validation failed: duplicate service name %q", name)
		}
		seenServices[name] = true

		svc.AllowedMethods = make(map[string]bool, len(svc.RawAllowedMethods))
		for _, m := range svc.RawAllowedMethods {
			trimmed := strings.TrimSpace(m)
			if trimmed != "" {
				svc.AllowedMethods[trimmed] = true
			}
		}

		svc.AllowedEvents = make(map[string]bool, len(svc.RawAllowedEvents))
		for _, e := range svc.RawAllowedEvents {
			trimmed := strings.TrimSpace(e)
			if trimmed != "" {
				svc.AllowedEvents[trimmed] = true
			}
		}

		svc.UserTokenExemptMethods = make(map[string]bool, len(svc.RawUserTokenExemptMethods))
		for _, m := range svc.RawUserTokenExemptMethods {
			trimmed := strings.TrimSpace(m)
			if trimmed != "" {
				svc.UserTokenExemptMethods[trimmed] = true
			}
		}

		svc.UserTokenExemptEvents = make(map[string]bool, len(svc.RawUserTokenExemptEvents))
		for _, e := range svc.RawUserTokenExemptEvents {
			trimmed := strings.TrimSpace(e)
			if trimmed != "" {
				svc.UserTokenExemptEvents[trimmed] = true
			}
		}
	}

	return &pol, nil
}
