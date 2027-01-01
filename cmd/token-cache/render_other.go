//go:build !linux

package main

import (
	"context"
	"errors"
	"net/url"
)

type lightPanda struct{}

var errLightPandaPlatform = errors.New("LightPanda rendering requires Linux x86-64")

func findLightPanda(context.Context) (*lightPanda, error) {
	return nil, errLightPandaPlatform
}

func (b *lightPanda) close() {}

func (b *lightPanda) render(context.Context, *url.URL, []robotRule, renderPolicy) (string, error) {
	return "", errLightPandaPlatform
}
