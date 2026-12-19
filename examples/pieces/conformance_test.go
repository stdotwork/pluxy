package main

import (
	"testing"

	"github.com/stdotwork/pluxy/conformance"
)

func TestConformance(t *testing.T) {
	conformance.Run(t, conformance.Target{Manifest: conformance.BuildExtension(t, "pluxy-extension.json", ".")})
}
