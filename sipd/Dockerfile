# syntax=docker/dockerfile:1

FROM debian:bookworm-slim AS build

ARG PJPROJECT_VERSION=2.15.1

RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential \
        ca-certificates \
        curl \
        libopencore-amrnb-dev \
        libopencore-amrwb-dev \
        libssl-dev \
        libvo-amrwbenc-dev \
        patch \
        pkg-config \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /build

RUN curl -fsSL "https://github.com/pjsip/pjproject/archive/refs/tags/${PJPROJECT_VERSION}.tar.gz" \
        -o pjproject.tar.gz \
    && echo "8f3bd99caf003f96ed8038b8a36031eb9d8cd9eaea1eaff7e01c2eef6bd55706  pjproject.tar.gz" \
        | sha256sum -c - \
    && tar xzf pjproject.tar.gz

COPY patches/opencore-amr.patch /build/opencore-amr.patch

WORKDIR /build/pjproject-2.15.1

RUN patch -p1 < /build/opencore-amr.patch \
    && printf '%s\n' \
        '#define PJSIP_MAX_URL_SIZE 2048' \
        '#define PJMEDIA_HAS_OPENCORE_AMRNB_CODEC 1' \
        '#define PJMEDIA_HAS_OPENCORE_AMRWB_CODEC 1' \
        > pjlib/include/pj/config_site.h

RUN ./configure \
        --prefix=/opt/pj \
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
        CFLAGS='-O2 -fPIC' \
        CXXFLAGS='-O2 -fPIC' \
    && make dep \
    && make -j"$(nproc)" \
    && make install

COPY src/engine.cpp /build/engine.cpp
COPY src/daemon.cpp /build/daemon.cpp

RUN g++ -std=c++17 -O2 /build/engine.cpp /build/daemon.cpp -o /build/jio-sip \
        $(PKG_CONFIG_PATH=/opt/pj/lib/pkgconfig pkg-config --cflags --libs --static libpjproject)

FROM debian:bookworm-slim AS runtime

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        libopencore-amrnb0 \
        libopencore-amrwb0 \
        libssl3 \
        libstdc++6 \
        libvo-amrwbenc0 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /build/jio-sip /usr/local/bin/jio-sip
RUN ln -sf /usr/local/bin/jio-sip /usr/local/bin/jio-sipd

WORKDIR /config
EXPOSE 5061/udp
ENTRYPOINT ["/usr/local/bin/jio-sip"]
CMD ["daemon"]
