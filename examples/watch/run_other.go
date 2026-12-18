//go:build !darwin

package main

import "context"

func run(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
