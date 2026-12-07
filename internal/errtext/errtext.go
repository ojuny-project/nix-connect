// Package errtext keeps user-facing error text free of internal package
// prefixes. The daemon keeps the prefixed strings internally.
package errtext

import "strings"

var prefixes = []string{
	"service: ",
	"jobs: ",
	"deploy: ",
	"httpapi: ",
	"state: ",
	"pairing: ",
	"consent: ",
	"nixconnect: ",
	"agent: ",
	"info: ",
	"registry: ",
	"discovery: ",
	"identity: ",
}

// Message returns the error text without leading internal package prefixes.
func Message(err error) string {
	if err == nil {
		return ""
	}
	return Clean(err.Error())
}

// Clean removes leading internal package prefixes from a message.
func Clean(text string) string {
	for {
		trimmed := false
		for _, prefix := range prefixes {
			if strings.HasPrefix(text, prefix) {
				text = strings.TrimPrefix(text, prefix)
				trimmed = true
				break
			}
		}
		if !trimmed {
			return text
		}
	}
}
