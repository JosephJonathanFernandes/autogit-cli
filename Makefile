BINARY := autogit

.PHONY: all build test vet fmt clean

all: fmt vet test build

build:
	go build -o $(BINARY) ./cmd/autogit

test:
	go test -v ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -f $(BINARY) $(BINARY).exe
