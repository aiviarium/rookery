# Client halves {#client_halves}

A plugin's client half runs in the Sparrow desktop app, beside Rookery's console. Rookery serves it as a web module, `rookery.p.<plugin>.client`, which the hub sends to people signed in.

Name it as `client` in the plugin node of `plugin.heron`: a prebuilt ES module ending in `.js` or `.mjs`, inside the plugin's folder. Rookery builds nothing; it publishes the file as it is.

## A client half {#a_client_half}

```js title="client.js"
export default function load(host) {
  console.info(`${host.module.id} loaded`)
  host.onDispose(() => console.info(`${host.module.id} unloaded`))
}
```

The console calls the module's default export when it loads it. It gets `host`: `host.module.id`, the plugin's id, and `host.onDispose`, which takes a callback that runs when the console unloads the plugin. The module calls the plugin's facets and the platform's through the console's session, as the person signed in, so it sees only what they may see.

## Where the module goes {#where_the_module_goes}

The module goes into the hub's modules directory, `/var/lib/rookery/hub/modules`.

Rookery itself has no UI. The console is part of Crow, which draws it for every `rookery.console` facet it finds; plugins' client halves load inside it.
