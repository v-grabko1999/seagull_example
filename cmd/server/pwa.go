//go:build pwa

package main

import (
	"net/http"

	"github.com/seagull-rpc/seagull_example/clients/apps/pwa"
)

func ui() http.Handler { return pwa.Handler() }
