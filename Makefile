GO ?= go
VERSION_FILE := VERSION
WINDOWS_RESOURCES := rsrc_windows_386.syso rsrc_windows_amd64.syso
P10_IMAGE ?= ctlr-build:p10

.PHONY: build install linux darwin darwin-app windows windows-amd64 windows-386 ip10 p10 print-version resources release bump

build:
	$(GO) build -o dist/ .

ifeq ($(shell uname -s 2>/dev/null),Linux)
linux install:
	@sh scripts/linux-go.sh $@ $(if $(filter-out file,$(origin GO)),"$(GO)")
else
install:
	@set -e; \
	bin_dir=$$($(GO) env GOBIN); \
	if [ -z "$$bin_dir" ]; then \
		go_path=$$($(GO) env GOPATH); \
		bin_dir=$${go_path%%:*}/bin; \
	fi; \
	ctlr="$$bin_dir/ctlr"; \
	if [ -x "$$ctlr" ]; then \
		"$$ctlr" stop; \
	elif command -v ctlr >/dev/null 2>&1; then \
		ctlr stop; \
	fi; \
	$(GO) install .; \
	"$$ctlr" start

linux:
	GOOS=$@ CGO_ENABLED=1 $(GO) build -trimpath -ldflags='-s -w' -o dist/$@/ .
endif

darwin:
	GOOS=$@ CGO_ENABLED=1 $(GO) build -trimpath -ldflags='-s -w' -o dist/$@/ .

darwin-app: darwin
	@set -eu; $(require_version); \
		contents=dist/darwin/ctlr.app/Contents; \
		mkdir -p "$$contents/MacOS"; \
		install -m 0755 dist/darwin/ctlr "$$contents/MacOS/ctlr"; \
		sed "s/@VERSION@/$$version/g" packaging/macos/Info.plist.in > "$$contents/Info.plist"; \
		codesign --force --sign - dist/darwin/ctlr.app

ip10:
	docker build --platform linux/amd64 -t "$(P10_IMAGE)" - < Dockerfile.p10

ifneq ($(filter p10,$(MAKECMDGOALS)),)
P10_HOST := $(shell unset ID VERSION_ID; \
	if [ -r /etc/os-release ]; then . /etc/os-release; \
	elif [ -r /usr/lib/os-release ]; then . /usr/lib/os-release; fi; \
	case "$$ID:$$VERSION_ID" in (altlinux:10|altlinux:10.*) printf yes;; esac)
endif

ifeq ($(P10_HOST),yes)
p10: install
else
p10:
	@docker image inspect "$(P10_IMAGE)" >/dev/null 2>&1 || { echo 'ALT p10 build image not found. Run make ip10 first.' >&2; exit 1; }
	mkdir -p dist/p10
	docker run --rm --platform linux/amd64 --user "$$(id -u):$$(id -g)" \
		--env HOME=/tmp --env CGO_ENABLED=1 --env GOOS=linux --env GOARCH=amd64 \
		--mount "type=bind,source=$(CURDIR),target=/app,readonly" \
		--mount "type=bind,source=$(CURDIR)/dist/p10,target=/out" \
		-w /app "$(P10_IMAGE)" go build -trimpath -ldflags='-s -w' -o /out/ctlr .
endif

windows: windows-amd64 windows-386

windows-amd64 windows-386: windows-%:
	GOOS=windows GOARCH=$* CGO_ENABLED=0 $(GO) build -trimpath -ldflags='-s -w' -o dist/windows-$*/ .

validate_version = LC_ALL=C awk -F. '{ sub(/\r$$/, ""); if (NR != 1 || $$0 !~ /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$$/ || $$1 > 65535 || $$2 > 65535 || $$3 > 65535) bad = 1 } END { if (NR != 1 || bad) exit 1; print }'
read_version = $(validate_version) $(VERSION_FILE)
require_version = version=$$($(read_version)) || { echo 'Invalid $(VERSION_FILE): expected X.Y.Z (components 0 through 65535, no leading zeros).' >&2; exit 1; }

generate_resources = (host_os=$$($(GO) env GOHOSTOS) && host_arch=$$($(GO) env GOHOSTARCH) && \
	GOOS=$$host_os GOARCH=$$host_arch $(GO) run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,386 --file-version "$$version" --product-version "$$version")

print-version:
	@$(require_version); printf '%s\n' "$$version"

resources:
	@$(require_version); $(generate_resources)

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

bump: export CTLR_BUMP_VERSION := $(value VERSION)
bump:
	@set -eu; \
	$(require_version); \
	if [ -z "$$CTLR_BUMP_VERSION" ]; then \
		new_version=$$(printf '%s\n' "$$version" | LC_ALL=C awk -F. '$$3 < 65535 {printf "%d.%d.%d\n", $$1, $$2, $$3+1; ok=1} END {if (!ok) exit 1}') || { \
			echo 'Patch version is already 65535. Specify the next version with VERSION=X.Y.Z.' >&2; exit 1; \
		}; \
	else \
		new_version=$$(printf '%s\n' "$$CTLR_BUMP_VERSION" | $(validate_version)) || { \
			echo 'Invalid VERSION: expected X.Y.Z (components 0 through 65535, no leading zeros).' >&2; exit 1; \
		}; \
	fi; \
	git symbolic-ref --quiet HEAD >/dev/null || { echo 'Switch to a branch before bumping the version.' >&2; exit 1; }; \
	status=$$(git status --porcelain --untracked-files=normal); \
	if [ -n "$$status" ]; then echo 'Commit or remove existing worktree changes before bumping the version.' >&2; exit 1; fi; \
	git ls-files --error-unmatch -- $(VERSION_FILE) $(WINDOWS_RESOURCES) >/dev/null; \
	if [ "$$version" = "$$new_version" ]; then echo "Version $$version is already set." >&2; exit 1; fi; \
	version=$$new_version; tag=v$$version-lw; ref=refs/tags/$$tag; \
	if git show-ref --verify --quiet "$$ref"; then echo "Local tag $$tag already exists." >&2; exit 1; fi; \
	remote_tags=$$(git ls-remote --refs origin "$$ref"); \
	if [ -n "$$remote_tags" ]; then echo "Tag $$tag already exists on origin." >&2; exit 1; fi; \
	printf '%s\n' "$$version" > $(VERSION_FILE); \
	$(generate_resources); \
	git commit -m "chore(release): bump version to $$version" -- $(VERSION_FILE) $(WINDOWS_RESOURCES); \
	git tag --no-sign "$$tag" HEAD; \
	if ! git -c push.followTags=false push origin "$$ref:$$ref"; then \
		echo "Commit and local tag $$tag were kept. To retry: git push origin $$ref" >&2; exit 1; \
	fi; \
	echo "Pushed $$tag. Run Build and Release for this tag with release and all platforms selected."
