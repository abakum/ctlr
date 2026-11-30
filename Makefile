GO ?= go
COMMAND := cmd/ctlr
VERSION_FILE := $(COMMAND)/VERSION
WINDOWS_RESOURCES := $(addprefix $(COMMAND)/rsrc_windows_,386.syso amd64.syso)
P10_IMAGE ?= ctlr-build:p10

.PHONY: build linux darwin windows windows-amd64 windows-386 ip10 p10 resources release

build:
	$(GO) build -o dist/ ./$(COMMAND)

linux darwin:
	GOOS=$@ CGO_ENABLED=1 $(GO) build -o dist/$@/ ./$(COMMAND)

ip10:
	docker build --platform linux/amd64 -t "$(P10_IMAGE)" - < Dockerfile.p10

p10:
	@docker image inspect "$(P10_IMAGE)" >/dev/null 2>&1 || { echo 'ALT p10 build image not found. Run make ip10 first.' >&2; exit 1; }
	mkdir -p dist/p10
	docker run --rm --platform linux/amd64 --user "$$(id -u):$$(id -g)" \
		--env HOME=/tmp --env CGO_ENABLED=1 --env GOOS=linux --env GOARCH=amd64 \
		--mount "type=bind,source=$(CURDIR),target=/app,readonly" \
		--mount "type=bind,source=$(CURDIR)/dist/p10,target=/out" \
		-w /app "$(P10_IMAGE)" go build -trimpath -ldflags='-s -w' -o /out/ctlr ./$(COMMAND)

windows: windows-amd64 windows-386

windows-amd64 windows-386: windows-%:
	GOOS=windows GOARCH=$* CGO_ENABLED=0 $(GO) build -trimpath -ldflags='-s -w' -o dist/windows-$*/ ./$(COMMAND)

# Both release steps read the same version as the executable.
read_version = LC_ALL=C awk -F. '{ sub(/\r$$/, ""); if (NR != 1 || $$0 !~ /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$$/ || $$1 > 65535 || $$2 > 65535 || $$3 > 65535) bad = 1 } END { if (NR != 1 || bad) exit 1; print }' $(VERSION_FILE)
require_version = version=$$($(read_version)) || { echo 'Invalid $(VERSION_FILE): expected X.Y.Z (components 0 through 65535, no leading zeros).' >&2; exit 1; }

resources:
	@$(require_version); \
	host_os=$$($(GO) env GOHOSTOS) && host_arch=$$($(GO) env GOHOSTARCH) && \
	cd $(COMMAND) && \
	GOOS=$$host_os GOARCH=$$host_arch $(GO) run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,386 --file-version "$$version" --product-version "$$version"

release: resources
	@set -e; $(require_version); \
	git ls-files --error-unmatch -- $(VERSION_FILE) $(WINDOWS_RESOURCES) >/dev/null; \
	status=$$(git status --porcelain --untracked-files=normal); \
	if [ -n "$$status" ]; then \
		echo 'Working tree is not clean. Review and commit the version and generated resources before tagging.' >&2; exit 1; \
	fi; \
	tag=v$$version-lw; head=$$(git rev-parse --verify HEAD); \
	if git show-ref --verify --quiet "refs/tags/$$tag"; then \
		if [ "$$(git rev-parse --verify "refs/tags/$$tag^{commit}")" != "$$head" ]; then \
			echo "Tag $$tag already exists and does not point to HEAD." >&2; exit 1; \
		fi; \
		echo "Tag $$tag already points to HEAD."; \
	else \
		git tag --no-sign "$$tag" "$$head"; \
		echo "Created local tag $$tag."; \
	fi
