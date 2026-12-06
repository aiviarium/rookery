# Unity

The Unity CLI is `unity` (on the PATH that `agent-env` and login shells provide).
Its skills are registered with the coding agents installed here. Prefer them and
`unity --help` over guessing commands.

## Before the first use

1. Signing in needs a person once: `unity auth login` prints a URL to open.
   `unity auth status` tells you whether that has happened. Do not work around a
   missing sign-in.
2. The license is yours to handle. When `unity license status` shows none active,
   or the editor reports "No valid Unity Editor license found":

       unity license activate
       unity license activate --personal --accept-eula   # if the first activated nothing

   The owner has agreed to those terms for this machine, so do not ask again.

## Editors

{% if 'unity/editor' in rookery_plugin_features %}
{{ rookery_unity_editor_version | default('6000.7.0b8') }} is preinstalled. Install another when a project needs it.
{% else %}
None is preinstalled. They are large and belong to a project.
{% endif %}

    unity editors --installed
    unity install VERSION --module webgl --yes --accept-eula
    unity modules VERSION            # what an installed editor can add

Editors are installed in `~/Unity/Hub/Editor/VERSION`. Pick the version the project
requires (`unity projects info PATH`).

## Running

- For builds, tests and scripted work use `unity build`, `unity test` and
  `unity run`. They run the editor in batch mode without a window.
- To drive a live editor, start it on the shared desktop with `agent-env unity
  open PATH` and read `/etc/rookery/guides/desktop.md` first.
- Set `UNITY_NON_INTERACTIVE=1` in scripts so nothing waits for an answer.

{% if rookery_workstation_software_rendering | default(false) | bool %}
## On a CPU-rendered desktop

- Start the editor with `-force-glcore`. Mesa's llvmpipe OpenGL is faster and
  more complete for the editor than lavapipe Vulkan.
- Prefer batch mode (`unity build`, `unity test`, `unity run`) and
  `-nographics` where a job doesn't need rendering.
- Set Interaction Mode to "Monitor Refresh Rate", or to a custom idle time.
  An idle editor then stops using CPU.
- Turn off Auto Generate lighting, and keep the Scene view's post-processing,
  gizmos and animated materials off.
- In play mode, use a small Game view resolution, the lowest Quality level and
  `Application.targetFrameRate = 30`. Turn VSync, MSAA, shadows and realtime
  GI off.
- Expect a few frames per second in complex scenes. That is enough for an
  agent that clicks through the editor, not for judging visuals.
{% endif %}

## Version control

Unity Version Control's command line client is `cm`, from Unity's apt
repository, which apt updates. It works without the Unity CLI. Its
configuration and caches are in `~/.plastic4`.

    cm workspace create WORKSPACE PATH --repository=REPO@SERVER
    cm update                                     # bring the workspace up to date
    cm checkin -m "MESSAGE"                       # commit the workspace's changes

Signing in is optional, because not every Unity account has Version Control.
When a project's server needs it, run the **Sign in to Unity Version Control**
action. It runs `cm configure` in a terminal, which asks for the server and
signs in with your Unity ID. Leave it signed out otherwise.

`~/.plastic4/client.conf` names the server and the working mode.
