# Tareas de desarrollo de DaTo (versión Go).
GO ?= go
BIN := bin/dato

.PHONY: correr compilar compilar-arm64 compilar-amd64 probar paridad formato revisar

correr:            ## Arranca el servidor con la configuración de .env
	$(GO) run ./cmd/dato

compilar:          ## Binario para esta máquina
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/dato

compilar-arm64:    ## Binario para Oracle Always Free (Ampere)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "-s -w" -o $(BIN)-linux-arm64 ./cmd/dato

compilar-amd64:    ## Binario para un servidor Linux x86
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o $(BIN)-linux-amd64 ./cmd/dato

probar:            ## Todas las pruebas. Las de integración necesitan DATO_TEST_DB_NAME (ver README)
	$(GO) vet ./...
	$(GO) test -p 1 ./...

paridad:           ## Regenera los casos de paridad con las fórmulas de la app en Python
	python3 tests/paridad/generar_golden.py
	$(GO) test ./internal/services/ -run Paridad -v

formato:
	gofmt -w cmd internal web

revisar:           ## Qué cambiaría en la base de datos, sin tocar nada
	$(GO) run ./cmd/dato migrar --ver
