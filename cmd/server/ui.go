//go:build !pwa

package main

import "net/http"

func ui() http.Handler { return nil }
