# third_party

`opencore-amr/` is the vendored AMR-NB/AMR-WB source used by pjproject.

It is kept here for reference and offline/native builds. The Docker build uses
the Debian packages instead:

- `libopencore-amrnb-dev` / `libopencore-amrwb-dev` — AMR-NB and AMR-WB decode
- `libvo-amrwbenc-dev` — AMR-WB encode

AMR is **not** removed from this project. The pjmedia patch in
`patches/opencore-amr.patch` enables octet-aligned AMR, sets the Jio bitrate,
and adds the `mode-set` parameter that JUICE expects.
