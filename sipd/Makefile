SHELL := /bin/bash

PREFIX      ?= /usr/local
DESTDIR     ?=
BUILD_DIR   ?= build
JOBS        ?= $(shell nproc)

PJ_VERSION  := 2.15.1
PJ_SHA256   := 8f3bd99caf003f96ed8038b8a36031eb9d8cd9eaea1eaff7e01c2eef6bd55706
PJ_TARBALL  := $(BUILD_DIR)/pjproject-$(PJ_VERSION).tar.gz
PJ_SRC      := $(BUILD_DIR)/pjproject-$(PJ_VERSION)
PJ_PREFIX   := $(abspath $(BUILD_DIR)/pj-install)
PJ_PC       := $(PJ_PREFIX)/lib/pkgconfig/libpjproject.pc

BIN         := jio-sip
SRC         := src/engine.cpp src/daemon.cpp
CXX         ?= g++
CXXFLAGS    ?= -O2 -std=c++17

.PHONY: all build deps docker install uninstall check clean distclean

all: $(BIN)
build: $(BIN)

deps:
	sudo apt-get update
	sudo apt-get install -y --no-install-recommends \
		build-essential \
		ca-certificates \
		curl \
		libopencore-amrnb-dev \
		libopencore-amrwb-dev \
		libssl-dev \
		libvo-amrwbenc-dev \
		patch \
		pkg-config

docker:
	docker compose build

$(PJ_TARBALL):
	mkdir -p $(BUILD_DIR)
	curl -fsSL "https://github.com/pjsip/pjproject/archive/refs/tags/$(PJ_VERSION).tar.gz" -o $@
	echo "$(PJ_SHA256)  $@" | sha256sum -c -

$(PJ_SRC)/.patched: $(PJ_TARBALL) patches/opencore-amr.patch
	tar xzf $(PJ_TARBALL) -C $(BUILD_DIR)
	cd $(PJ_SRC) && patch -p1 < $(CURDIR)/patches/opencore-amr.patch
	printf '%s\n' \
		'#define PJSIP_MAX_URL_SIZE 2048' \
		'#define PJMEDIA_HAS_OPENCORE_AMRNB_CODEC 1' \
		'#define PJMEDIA_HAS_OPENCORE_AMRWB_CODEC 1' \
		> $(PJ_SRC)/pjlib/include/pj/config_site.h
	touch $@

$(PJ_PC): $(PJ_SRC)/.patched
	cd $(PJ_SRC) && ./configure \
		--prefix=$(PJ_PREFIX) \
		--disable-video \
		--disable-sound \
		--disable-libyuv \
		--disable-ffmpeg \
		--disable-v4l2 \
		--disable-opus \
		--disable-libwebrtc \
		--disable-sdl \
		--disable-openh264 \
		--disable-vpx \
		--disable-gsm-codec \
		--disable-speex-codec \
		--disable-speex-aec \
		--disable-ilbc-codec \
		--disable-g7221-codec \
		--disable-l16-codec \
		CFLAGS='-O2 -fPIC' CXXFLAGS='-O2 -fPIC'
	cd $(PJ_SRC) && $(MAKE) dep && $(MAKE) -j$(JOBS) && $(MAKE) install
	touch $@

$(BIN): $(SRC) $(PJ_PC)
	$(CXX) $(CXXFLAGS) $(SRC) -o $@ \
		$$(PKG_CONFIG_PATH=$(PJ_PREFIX)/lib/pkgconfig pkg-config --cflags --libs --static libpjproject)

check: $(BIN)
	./$(BIN) --help

install: $(BIN)
	install -Dm755 $(BIN) $(DESTDIR)$(PREFIX)/bin/jio-sip
	ln -sf jio-sip $(DESTDIR)$(PREFIX)/bin/jio-sipd
	@echo
	@echo "Installed jio-sip and jio-sipd."
	@echo "This daemon is normally driven by the Vani backend over the control socket."

uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/jio-sip $(DESTDIR)$(PREFIX)/bin/jio-sipd

clean:
	rm -f $(BIN)

distclean: clean
	rm -rf $(BUILD_DIR)
