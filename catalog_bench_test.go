package main

import (
	"database/sql"
	"testing"
)

func BenchmarkInitialize(b *testing.B) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	for b.Loop() {
		if e := initialize(db); e != nil {
			b.Fatal(e)
		}
	}
}

func BenchmarkOptionCode(b *testing.B) {
	for b.Loop() {
		optionCode("section", "3", "新店區")
	}
}
