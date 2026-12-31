//go:build pwa

package main

import (
	"net/http"

	"github.com/v-grabko1999/seagull_example/clients/apps/pwa"
)

func ui() http.Handler { return pwa.Handler() }
