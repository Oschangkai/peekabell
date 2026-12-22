package main

import (
	"database/sql"
	"testing"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
)

func BenchmarkInitialize(b *testing.B) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	for b.Loop() {
		if e := store.Initialize(db); e != nil {
			b.Fatal(e)
		}
	}
}

func BenchmarkOptionCode(b *testing.B) {
	for b.Loop() {
		search.OptionCode("section", "3", "新店區")
	}
}
