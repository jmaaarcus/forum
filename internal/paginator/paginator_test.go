package paginator

import (
	"math"
	"strconv"
	"testing"
)

func TestPageOffset(t *testing.T) {
	offset, errData := pageOffset(Params{Page: 3, PerPage: 20})
	if errData != nil {
		t.Fatalf("pageOffset returned error: %v", errData)
	}
	if offset != 40 {
		t.Fatalf("pageOffset = %d, want 40", offset)
	}
}

func TestPageOffsetRejectsOverflow(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("int values cannot overflow int64 on this platform")
	}
	_, errData := pageOffset(Params{Page: math.MaxInt, PerPage: math.MaxInt})
	if errData == nil {
		t.Fatal("pageOffset accepted an overflowing offset")
	}
}

func TestMetadataForEmptyCollection(t *testing.T) {
	data, errData := metadata(0, Params{Page: 1, PerPage: 20})
	if errData != nil {
		t.Fatalf("metadata returned error: %v", errData)
	}
	if data.LastPage != 1 || data.TotalItems != 0 || data.From != 0 || data.To != 0 {
		t.Fatalf("unexpected empty metadata: %#v", data)
	}
}

func TestMetadataRejectsOutOfRangePage(t *testing.T) {
	_, errData := metadata(21, Params{Page: 4, PerPage: 10})
	if errData == nil {
		t.Fatal("metadata accepted an out-of-range page")
	}
}
