package store

import (
	"testing"
	"time"
)

// TestMemoryStoreExercise 用共享语义套件校验内存实现。
func TestMemoryStoreExercise(t *testing.T) {
	exerciseStore(t, func(t *testing.T, now func() time.Time) Store {
		s := NewMemoryStore()
		s.Now = now
		return s
	})
}
