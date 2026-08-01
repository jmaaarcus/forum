package routes

import (
	"reflect"
	"testing"
)

func TestNormalizeTags(t *testing.T) {
	input := []string{"#Go_Lang, MongoDB", "go-lang", " C++ ", "x", "web sockets"}
	want := []string{"go-lang", "mongodb", "web-sockets"}
	if got := normalizeTags(input); !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeTags() = %#v, want %#v", got, want)
	}
}

func TestNormalizeTagsLimitsAndDeduplicates(t *testing.T) {
	input := []string{"a1,a2,a3,a4,a5,a6,a7,a8,a9,a10,a11,a1"}
	got := normalizeTags(input)
	if len(got) != questionMaxTags {
		t.Fatalf("normalizeTags() returned %d tags, want %d", len(got), questionMaxTags)
	}
	if got[0] != "a1" || got[len(got)-1] != "a10" {
		t.Fatalf("unexpected normalized tags: %#v", got)
	}
}

func TestTitleTermsRemovesStopWordsAndDuplicates(t *testing.T) {
	got := titleTerms("How to solve solve a quadratic equation in Go?")
	want := []string{"solve", "quadratic", "equation", "go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("titleTerms() = %#v, want %#v", got, want)
	}
}
