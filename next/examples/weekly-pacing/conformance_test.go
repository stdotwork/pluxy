package main

import (
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
	})
}
