.PHONY: run test race vet build clean
run:
	go run .
test:
	go test ./...
race:
	go test -race ./...
vet:
	go vet ./...
build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/testpilot .
clean:
	rm -rf bin
