//go:build !linux

package main

import (
	"context"
	"errors"
	"net/url"
)

type lightPanda struct{}

var errLightPandaPlatform = errors.New("the isolated LightPanda experiment requires Linux x86-64")

func findLightPanda() (*lightPanda, error) {
	return nil, errLightPandaPlatform
}

func (b *lightPanda) close() {}

func (b *lightPanda) render(context.Context, string, string, *url.URL) (string, error) {
	return "", errLightPandaPlatform
}
