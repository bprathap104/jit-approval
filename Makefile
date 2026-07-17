.PHONY: build-images build-ui

REG ?= jit-approval
TAG ?= local

build-images:
	docker build -f approval-gate/plugin/Dockerfile -t $(REG)/approval-plugin:$(TAG) .
	docker build -f approval-gate/api/Dockerfile -t $(REG)/approval-gate-api:$(TAG) .

build-ui:
	cd approval-gate/ui && npm ci && npm run build && gzip -kf extension.tar
