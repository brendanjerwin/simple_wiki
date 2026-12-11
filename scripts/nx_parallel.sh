#!/usr/bin/env bash
# Resolves sensible default Nx parallelism for CPU-bound tasks and E2E slices.
# Source this file to get NX_PARALLEL_DEFAULT and E2E_PARALLEL_DEFAULT.
# Respects explicit NX_PARALLEL / E2E_PARALLEL overrides and caps to 4 in CI.

_sw_detect_cpus() {
  if command -v nproc >/dev/null 2>&1; then
    nproc
  elif command -v sysctl >/dev/null 2>&1; then
    sysctl -n hw.ncpu 2>/dev/null || echo 4
  else
    echo 4
  fi
}

_sw_cpus="$(_sw_detect_cpus)"
if [[ "${CI:-}" == "true" ]]; then
  NX_PARALLEL_DEFAULT="${NX_PARALLEL:-4}"
  E2E_PARALLEL_DEFAULT="${E2E_PARALLEL:-2}"
else
  _cpu_par="$_sw_cpus"
  (( _cpu_par < 4 )) && _cpu_par=4
  (( _cpu_par > 12 )) && _cpu_par=12
  NX_PARALLEL_DEFAULT="${NX_PARALLEL:-$_cpu_par}"

  _e2e_par=$(( _sw_cpus / 4 ))
  (( _e2e_par < 2 )) && _e2e_par=2
  (( _e2e_par > 6 )) && _e2e_par=6
  E2E_PARALLEL_DEFAULT="${E2E_PARALLEL:-$_e2e_par}"
fi
export NX_PARALLEL_DEFAULT E2E_PARALLEL_DEFAULT
