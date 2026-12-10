# Graphics {#graphics}

A workstation's desktop renders on the host's GPU when it has one. CPU rendering is a fallback,
and a choice, never a lock.

<rule id="graphics_default" refs="system.host_daemon">
<when>the workstation's desktop feature is applied</when>
<must>offer the config `software_rendering`, default off, which forces CPU rendering even when the host has a GPU, and with it off set nothing that forces Mesa's software drivers, so programs use the GPU when there is one and Mesa falls back to llvmpipe and lavapipe by itself when there is not</must>
</rule>

<rule id="graphics_groups" refs="system.host_daemon">
<when>the host has `/dev/dri` and is not a container</when>
<must>put the [agent account](#hosts.hosts.agent_account) in the `render` and `video` groups, whether or not CPU rendering is forced</must>
<rationale>a program can then open the GPU even when the desktop itself renders on the CPU</rationale>
</rule>

<rule id="graphics_node" refs="system.host_daemon">
<when>CPU rendering is not forced</when>
<must>give the desktop's display and the agent's shells one render node: the config `render_node` when set, a render node path or a PCI address, else the only openable render node, else of several the first whose `boot_vga` is not `1` (the discrete GPU), else the first; write the choice as `node=`, `pci=` and `driver=` lines to `rookery-gpu` in the agent's runtime directory; and when the host has several GPUs export `DRI_PRIME` for the chosen one, and for the `nvidia` driver the NVIDIA PRIME offload variables</must>
<rationale>a laptop's integrated GPU must not take the work from its discrete one</rationale>
</rule>

<rule id="graphics_forced" refs="system.host_daemon">
<when>CPU rendering is forced</when>
<must>render with Mesa's llvmpipe and lavapipe through the environment variables that select them, and choose no render node</must>
</rule>

<rule id="graphics_guide" refs="system.host_daemon">
<when>the workstation's desktop feature is applied</when>
<must>tell the agent in its guide which mode is on, where the choice is written, how to check it with `glxinfo -B` and `vulkaninfo --summary`, how to pick another GPU with `render_node`, and how to set `DRI_PRIME` for one program, and that NVIDIA's proprietary driver works through PRIME offload when it is installed but Rookery does not install it</must>
</rule>
