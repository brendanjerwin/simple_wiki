#!/bin/sh

# Let Go resolve the toolchain version required by go.mod.
#
# nixpkgs ships go 1.27.4, but go.mod requires 1.27.5 (the December stdlib CVE
# release). actions/setup-go exports GOTOOLCHAIN=local for every later step in
# a job, so in jobs that also run devbox (sonarcloud.yml) the nix go refuses to
# build anything:
#
#   go: go.mod requires go >= 1.27.5 (running go 1.27.4; GOTOOLCHAIN=local)
#
# With GOTOOLCHAIN=auto the nix package is only a bootstrap: `go` downloads the
# exact toolchain go.mod asks for, keeping go.mod the single source of truth.
# Drop this hook once nixpkgs indexes 1.27.5.
export GOTOOLCHAIN=auto
