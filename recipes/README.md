# Recipes

Set-ups that go with Rookery but are not done by the `rookery` program
itself. Each folder is one recipe with its own guide and a script that runs
it.

| Recipe | What it sets up |
| --- | --- |
| [`rescue-install`](rescue-install/) | Ubuntu on a server from its provider's rescue system, on two disks as a RAID 1, for when the provider's installer does not work. It ends ready for `rookery server install root@ADDRESS`, or enrols itself as a host on its first boot with `--invite`. |

A Rookery server is not a recipe: `rookery server install` sets one up, here
or over SSH. A server that hosts Incus and Docker machines is a host of type
`node` with the features `incus/server` or `docker/engine`.

## Get the recipes

```bash
curl -fsSL https://github.com/aiviarium/rookery/archive/refs/heads/main.tar.gz \
  | tar xz --strip-components=1 --wildcards '*/recipes'
```
