#!/usr/bin/env bash
# Chooses the render node the desktop and the agent's shells use. Source it,
# then call rookery_gpu_select. It sets and exports ROOKERY_GPU_NODE,
# ROOKERY_GPU_PCI, ROOKERY_GPU_DRIVER and ROOKERY_GPU_COUNT (all empty or 0
# without a usable GPU) and, when the host has several GPUs, DRI_PRIME and for
# the nvidia driver the PRIME offload variables.
# ROOKERY_RENDER_NODE is a render node such as /dev/dri/renderD129 or a PCI
# address such as 0000:01:00.0; empty picks the discrete GPU.

rookery_gpu_openable() { [[ -c $1 && -r $1 && -w $1 ]]; }

rookery_gpu_select() {
  local node='' want=${ROOKERY_RENDER_NODE:-} n name dev pci
  local -a nodes=()
  ROOKERY_GPU_NODE='' ROOKERY_GPU_PCI='' ROOKERY_GPU_DRIVER='' ROOKERY_GPU_COUNT=0
  for n in /dev/dri/renderD*; do
    if rookery_gpu_openable "$n"; then nodes+=("$n"); fi
  done
  ROOKERY_GPU_COUNT=${#nodes[@]}
  if [[ -n $want ]]; then
    if [[ $want != /* ]]; then want=$(readlink -f "/dev/dri/by-path/pci-${want}-render" 2>/dev/null || true); fi
    if [[ -n $want ]] && rookery_gpu_openable "$want"; then
      node=$want
    else
      echo "rookery: render_node '${ROOKERY_RENDER_NODE}' is not an openable render node; choosing one" >&2
    fi
  fi
  if [[ -z $node && ${#nodes[@]} -gt 0 ]]; then
    node=${nodes[0]}
    for n in "${nodes[@]}"; do
      name=${n##*/}
      if [[ $(cat "/sys/class/drm/$name/device/boot_vga" 2>/dev/null || true) != 1 ]]; then node=$n; break; fi
    done
  fi
  if [[ -n $node ]]; then
    name=${node##*/}
    dev=/sys/class/drm/$name/device
    ROOKERY_GPU_NODE=$node
    ROOKERY_GPU_PCI=$(basename "$(readlink -f "$dev" 2>/dev/null || true)")
    ROOKERY_GPU_DRIVER=$(basename "$(readlink "$dev/driver" 2>/dev/null || true)")
    if [[ $ROOKERY_GPU_PCI == . || $ROOKERY_GPU_PCI == / ]]; then ROOKERY_GPU_PCI=''; fi
    if [[ $ROOKERY_GPU_DRIVER == . || $ROOKERY_GPU_DRIVER == / ]]; then ROOKERY_GPU_DRIVER=''; fi
    if [[ $ROOKERY_GPU_COUNT -gt 1 && -n $ROOKERY_GPU_PCI ]]; then
      pci=${ROOKERY_GPU_PCI//[:.]/_}
      export DRI_PRIME="pci-$pci"
      if [[ $ROOKERY_GPU_DRIVER == nvidia ]]; then
        export __NV_PRIME_RENDER_OFFLOAD=1 __GLX_VENDOR_LIBRARY_NAME=nvidia
      fi
    fi
  fi
  export ROOKERY_GPU_NODE ROOKERY_GPU_PCI ROOKERY_GPU_DRIVER ROOKERY_GPU_COUNT
}
