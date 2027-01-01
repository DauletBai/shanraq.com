BLOOD ?= blood
export BLOOD_JOBS ?= 2
export BLOOD_CPU ?= generic
export GOMAXPROCS ?= 2
ifneq ($(wildcard /opt/homebrew/opt/llvm/bin/clang),)
export BLOOD_CC ?= /opt/homebrew/opt/llvm/bin/clang
export BLOOD_WASM_LD ?= /opt/homebrew/opt/lld/bin/wasm-ld
endif

.PHONY: test loom pulse pulse-wasm
test:
	$(BLOOD) test

loom:
	$(BLOOD) build loom.evaluate --release --target wasm32-unknown-unknown --emit cdylib -o loom.wasm

pulse:
	$(BLOOD) build pulse.main --release -o pulse

pulse-wasm:
	$(BLOOD) build pulse.evaluate --release --target wasm32-unknown-unknown --emit cdylib -o pulse.wasm
