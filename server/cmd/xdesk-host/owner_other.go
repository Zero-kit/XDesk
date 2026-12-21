//go:build !darwin

package main

import "context"

func acquireHost(context.Context) (func(), error) { return func() {}, nil }
