.PHONY: start stop migrate swagger

start:
	docker compose up -d --wait

stop:
	docker compose down

migrate:
	go run ./cmd/api migrate

swagger:
	swag init --parseDependency --parseInternal -g cmd/api/main.go -o docs
