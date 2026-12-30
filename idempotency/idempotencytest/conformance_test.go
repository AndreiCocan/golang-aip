package idempotencytest_test

import (
	"testing"

	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/idempotency/idempotencytest"
)

func TestMemoryStoreConformance(t *testing.T) {
	idempotencytest.RunStoreConformance(t, func(*testing.T) idempotency.Store {
		return idempotency.NewMemoryStore()
	})
}
