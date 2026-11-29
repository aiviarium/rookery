
/**
 * A type of connection: what its config holds, and which of its fields are sealed.
 */
export type ConnectionType = { id: string, label: string, 
/**
 * The JSON Schema of its config, without the fields that are secret.
 */
config: unknown, 
/**
 * The fields of its config whose values are sealed as the connection's credential, such as
 * `password`, or a GitHub App's private key and webhook secret. The caller sends them
 * together as the credential, one value or a JSON object.
 */
secrets: Array<string>, 
/**
 * Whether `connections.test` can try it.
 */
testable: boolean, };
