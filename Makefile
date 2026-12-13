BINARY     := gemini-bridge
BUILD_DIR  := bin
QUEUE_DIR  ?= /tmp/gemini_bridge
SHARED_BIN := $(QUEUE_DIR)/bin/$(BINARY)

.PHONY: build install test clean

build:
	@mkdir -p $(BUILD_DIR)
	go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/$(BINARY) ./cmd/gemini-bridge

install: build
	@mkdir -p $(QUEUE_DIR)/bin
	rm -f $(SHARED_BIN)
	cp $(BUILD_DIR)/$(BINARY) $(SHARED_BIN)
	chmod +x $(SHARED_BIN)

test:
	go test -race ./...

clean:
	rm -rf $(BUILD_DIR)
