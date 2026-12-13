//go:build !darwin

package main

import "bufio"

func (s *spike) pureGo(*bufio.Reader) {}
