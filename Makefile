.PHONY: verify fmt-check vet cyclo imports words test

verify: fmt-check vet cyclo imports words test

fmt-check:
	test -z "$$(gofmt -l .)"

vet:
	go vet ./...

cyclo:
	go tool gocyclo -over 25 .

imports:
	scripts/check-core-imports.sh

words:
	scripts/check-core-words.sh

test:
	go test -race ./...
