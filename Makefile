.PHONY: verify-db db-up db-down verify fmt-check vet cyclo imports words test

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

DB_URL := postgres://aag:aag@127.0.0.1:55432/aag?sslmode=disable

db-up:
	docker rm -f aag-test-db >/dev/null 2>&1 || true
	docker run -d --name aag-test-db -e POSTGRES_USER=aag -e POSTGRES_PASSWORD=aag -e POSTGRES_DB=aag \
		-p 127.0.0.1:55432:5432 postgres:17-alpine
	until docker exec aag-test-db pg_isready -U aag -d aag -h 127.0.0.1 >/dev/null 2>&1; do sleep 1; done

db-down:
	docker rm -f aag-test-db

verify-db: db-up
	AAG_TEST_DATABASE_URL='$(DB_URL)' $(MAKE) verify
