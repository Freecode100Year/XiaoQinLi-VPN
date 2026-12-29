//go:build !linux

package main

import "errors"

func receiveTun(string) (int, error) { return -1, errors.New("only on Android") }
