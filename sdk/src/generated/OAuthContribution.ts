
/**
 * An OAuth2 authorization code flow (with PKCE). The client id and secret are fixed here or read from
 * fields of the connection.
 */
export type OAuthContribution = { authorizeUrl: string, tokenUrl: string, scopes: Array<string>, clientId?: string, 
/**
 * The field holding the client id, when it is not fixed.
 */
clientIdField?: string, 
/**
 * The (secret) field holding the client secret, if the service needs one.
 */
clientSecretField?: string, 
/**
 * Extra query parameters for the authorization URL.
 */
params: Record<string, string>, };
