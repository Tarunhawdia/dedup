BINARY := dedup

.PHONY: build test vet fmt run clean install

build:
	go build -o $(BINARY) .

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

run: build
	./$(BINARY) .

install:
	go install .

clean:
	rm -f $(BINARY)
