# Vani local development

SHELL := /bin/bash

.PHONY: all api app site site-dev build check docker up down logs clean

all: check

api:
	cd backend && go run ./cmd/vanid

app:
	cd app && npm run dev

build:
	cd backend && go build -o ../bin/vanid ./cmd/vanid
	cd app && npm run build

check:
	cd backend && go vet ./...
	cd app && npm run build

site:
	cd web && npm run build

site-dev:
	cd web && npm run dev

docker:
	docker compose build

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f

clean:
	rm -rf bin app/dist web/dist backend/data
