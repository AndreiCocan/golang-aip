package lrotest_test

import (
	"testing"

	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/lro/lrotest"
)

func TestMemoryStoreConformance(t *testing.T) {
	lrotest.RunStoreConformance(t, func(*testing.T) lro.Store {
		return lro.NewMemoryStore()
	})
}
