# Docker mode {#docker}

A server runs as one container of one published image, on a machine that has only Docker. The image `ghcr.io/aiviarium/rookery` holds the `rookery` program, the hub program it runs and the CA certificates, and nothing else. A local host runs beside it, in a container of its own, only when asked for.

<rule id="docker_install" refs="system.command_line">
<must>install the server on any machine with only Docker (Linux, or macOS and Windows with Docker Desktop) as a Compose project whose one long-running service, `rookery`, runs the published image, writing secrets into files only it can read and never into the Compose file, its environment or argv</must>
</rule>

<rule id="docker_one_process" refs="system.server">
<must>run the hub, `rookery serve` and the built-in issuer in the `rookery` container under `rookery server run`, its first process, which starts each part, starts a part that exits again with a growing pause, and stops them all on the container's stop signal</must>
<then>the container stops when a part keeps failing after its retries, so that Docker's restart policy and the project's status show it</then>
</rule>

<rule id="docker_volumes" refs="system.server">
<must>keep the configuration in the volume `etc`, mounted at `/etc/rookery`, and the state in the volume `state`, mounted at `/var/lib/rookery`, and nothing the server needs in the container's own file system</must>
<then>a recreated container, of the same image or another release's, keeps the server as it was</then>
</rule>

<rule id="docker_refused_flags" refs="system.command_line">
<must>refuse `--private`, `--relay`, `--identity-port` and `--hub-port 7444`, and an edge address of `0.0.0.0` or `::` without a domain or names, naming each refusal and the fix</must>
</rule>

<rule id="docker_setup_inside" refs="system.server">
<must>run the server's setup inside containers of its own image and change nothing on the machine but the project folder and Docker's own state</must>
</rule>

<rule id="docker_project_taken" refs="system.command_line">
<if>the project folder holds no project yet while Docker holds containers or volumes of a Compose project of the same name</if>
<must>refuse before it writes or starts anything, saying to install into that project's folder, remove it with `rookery server uninstall --docker DIR --purge`, or set `COMPOSE_PROJECT_NAME` to install beside it</must>
<rationale>a second install under the same name would take over the first one's volumes and remove its containers as orphans</rationale>
<then>an install with `COMPOSE_PROJECT_NAME` writes that name into the project's Compose file, so later commands find the project without the variable</then>
</rule>

<rule id="docker_project_kept" refs="system.command_line">
<must>name the project, when installing into a folder or uninstalling one, with `COMPOSE_PROJECT_NAME` where it is set, else the name the folder's Compose file has, else `rookery`</must>
<rationale>an install run again in its folder without the variable would otherwise rename its project to another install's and take over that one's volumes</rationale>
</rule>

<rule id="docker_setup_stages" refs="system.server">
<must>run the setup in three stages, `files` and `config` as one-off runs of the `rookery` service that are removed when they end, and `finish` through the running server, the first two making the files and configuration the volumes keep and the last linking the hub and inviting the first admin</must>
</rule>

<rule id="docker_edge" refs="system.command_line">
<must>publish the client edge from the `rookery` container on loopback by default and on `--edge-address` when given, with port 443 and the hub port on that address, and refuse a taken port naming it and the fix</must>
</rule>

<rule id="docker_no_socket" refs="system.server">
<must>never give a container of the project the machine's Docker socket</must>
<then>the container that faces the edge can't start, change or remove containers on the machine</then>
</rule>

## Upgrades {#docker_upgrades}

<rule id="docker_upgrade" refs="system.server">
<must>upgrade a Docker install from the server's own upgrade call, with the same status and outcome as a systemd install: fetch the release's programs, check them against its signed checksums, keep them in the `state` volume beside the previous ones, restart the parts on them, and return to the previous programs and state when the server doesn't come up healthy</must>
</rule>

<rule id="docker_newer_program" refs="system.server">
<must>run, at each start of the container, the newer of the image's programs and the ones the latest upgrade kept</must>
<then>an upgrade survives a recreated container, and a project moved to a newer image runs that image's release</then>
</rule>

<rule id="docker_image_moved" refs="system.command_line">
<must>move the project's image to the release that runs, or to the one `--to` names, with `rookery server upgrade --docker DIR --image`, pulling it and recreating the `rookery` container, and return to the previous image when the server doesn't come up healthy</must>
</rule>

## Status and removal {#docker_status_and_removal}

<rule id="docker_status" refs="system.command_line">
<must>show the project and the server's own status with `--docker DIR`: each container's state and health and the command that shows its logs, each part `rookery server run` keeps with its restarts, the image's version and the version that runs, and the server's endpoints and link to the desktop</must>
</rule>

<rule id="docker_uninstall" refs="system.command_line">
<must>remove a Docker install with `rookery server uninstall --docker DIR`, stopping and removing the project's containers and network and keeping its volumes and folder, and remove the volumes and folder too only with `--purge` after a confirmation that names them, which `--yes` gives</must>
<then>the command first prints the backup command, and an install into the same folder after an uninstall without `--purge` finds the server as it was</then>
</rule>

<rule id="docker_backup" refs="system.server">
<must>back up, restore and move a Docker install with the same archive as any other install</must>
</rule>

## The local host {#docker_local}

<rule id="docker_local_console" refs="system.host_daemon">
<must>keep the local host and its nested machines away from the physical console by retaining Docker's device restrictions, with no privileged mode or host device mounts even when nested Docker cannot start</must>
</rule>

<rule id="docker_local_host" refs="system.host_daemon">
<must>offer, with `--local-host`, a host container of the machine image beside a Docker install, which joins it as a host by itself, and leave it out otherwise</must>
</rule>

<rule id="docker_local_nest" refs="system.command_line">
<must>make the local host a nest with the `docker/engine` feature and apply it during the install, so that a fresh install can make a machine with no further step</must>
</rule>

<rule id="docker_local_nest_engine" refs="system.command_line">
<must>keep the local host's Docker engine state in a volume of its own, so that its machines survive a recreated container</must>
</rule>

<rule id="docker_local_kept" refs="system.command_line">
<must>keep the local host's enrolment and rookeryd's state in volumes of their own, and when an install finds a container that holds the enrolment but runs no rookeryd, put the binary into it, start rookeryd with `rookery host start` and apply the host again</must>
<then>a container made again, by an upgrade of its image or an uninstall that kept the volumes, is the same host, with its machines, and a nest again once it is applied</then>
</rule>

<rule id="docker_local_profile_kept" refs="system.command_line">
<must>change the profile of an existing local host only while it is still a bare managed host without features, and leave a profile someone changed as it is</must>
</rule>

<rule id="docker_local_nest_failure" refs="system.command_line">
<must>report a failed apply of the local host with the job and the command that applies it again, and finish the install</must>
</rule>
