//go:build !linux && !windows && !darwin

package main

import "net/http"

func peerProcessAllowed(*http.Request) bool { return true }
