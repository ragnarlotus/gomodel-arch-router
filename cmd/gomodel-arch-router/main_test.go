package main

import (
	"testing"

	"github.com/ragnarlotus/gomodel-arch-router/internal/decisions"
)

func TestEmbeddedModelCard(t *testing.T) {
	if _, err := decisions.ParseTemplate(modelCard); err != nil {
		t.Fatal(err)
	}
}
