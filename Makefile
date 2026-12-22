.PHONY: build generate test

build: generate
	go build -trimpath -o peekabell .

generate:
	go generate .

test: generate
	go vet ./...
	go test -race ./...
