# rookery.feature@1 {#rookery_feature_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

An applied plugin feature: its state (the config it was applied with, its units, the plugin's version, the apply). The facet's other methods are the feature's actions, from the plugin's definition: each takes a struct and streams lines, or bytes for a terminal.

- Version: 1.0.0
- Implemented by: host.&lt;id>.f2.&lt;plugin>.&lt;feature>, published by rookeryd for each feature its last apply applied
- Hash: `017c682a814cdbebd0033a4716713ba046b540357f8460dcefb07cb589915dc515`
- Vectors: vectors/rookery.feature@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Feature {#rookery_feature_v1_service_0_feature}

The feature as applied.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `state` | unit | [FeatureState](#rookery_feature_v1_featurestate) | use |  | What the host's last apply made of the feature. (idempotent) |

## Types {#rookery_feature_v1_types}

### Value {#rookery_feature_v1_value}

union 79. A value whose type is known only at run time, like JSON with bytes, times and ids.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `null` | unit | No value. |
| 1 | `bool` | bool | true or false. |
| 2 | `int` | int | A signed 64-bit integer. |
| 3 | `float` | float64 | A 64-bit float. |
| 4 | `text` | string | A text string. |
| 5 | `bytes` | bytes | A byte string. |
| 6 | `time` | timestamp | A point in time. |
| 7 | `uuid` | uuid | A UUID. |
| 8 | `list` | list&lt;[Value](#rookery_feature_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_feature_v1_valuemap) | Values by name. |

### ValueMap {#rookery_feature_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_feature_v1_value)>.

### FeatureApply {#rookery_feature_v1_featureapply}

struct 128. The apply that last applied the feature.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | The profile revision it applied. |
| 1 | `at` | timestamp | When it ended. |

### FeatureState {#rookery_feature_v1_featurestate}

struct 129. What the host's last apply that succeeded made of the feature.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `plugin` | string | The plugin's id. |
| 1 | `feature` | string | The feature's id within the plugin. |
| 2 | `version` | string | The plugin's version. |
| 3 | `config` | [ValueMap](#rookery_feature_v1_valuemap) | The config it was applied with, by field, with every default filled in. Fields marked rookery.ui.secret are left out. |
| 4 | `units` | list&lt;string> | The systemd units it runs. |
| 5 | `applied` | [FeatureApply](#rookery_feature_v1_featureapply) | The apply. |
