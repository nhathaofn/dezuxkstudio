package watermark

import (
	"strconv"
	"testing"
)

func TestProvenanceBound(t *testing.T) {
	s := NewProvenanceStore()
	for i := range 5000 {
		s.Record(strconv.Itoa(i), TaskParams{})
	}
	if len(s.records) > 4096 {
		t.Fatal(len(s.records))
	}
	if _, ok := s.Get("4999"); !ok {
		t.Fatal("lost newest")
	}
}
