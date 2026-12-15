//go:build !uitest

package main

func newSecrets() *keyringSecrets { return &keyringSecrets{} }

func startUITest(*Bridge) {}
