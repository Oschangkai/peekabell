.PHONY: build generate catalog schema check-schema test

build: generate
	go build -trimpath -o peekabell .

generate: schema

catalog:
	go generate .

schema: catalog
	go run gen_schema.go catalog_data.go

check-schema: catalog
	go run gen_schema.go catalog_data.go -check $(SCHEMA_CHECK_FLAGS)

test: catalog
	go vet ./...
	go test -race ./...
