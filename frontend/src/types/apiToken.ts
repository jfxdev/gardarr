// Types for communication with the API v1/api-tokens

export type ApiTokenScope = "read" | "write";

export interface ApiTokenOwner {
  uuid: string;
  username: string;
  email: string;
}

export interface ApiToken {
  id: string;
  name: string;
  prefix: string;
  scope: ApiTokenScope;
  expires_at: string;
  expired: boolean;
  last_used_at?: string;
  last_used_ip?: string;
  created_at: string;
  owner?: ApiTokenOwner;
}

export interface CreateApiTokenRequest {
  name: string;
  scope: ApiTokenScope;
  /** Last day the token is valid, in YYYY-MM-DD format */
  expires_on: string;
}

export interface CreatedApiToken extends ApiToken {
  /** Plaintext token, only returned once at creation */
  token: string;
}

/** Accepted expiration dates (YYYY-MM-DD) in the application timezone */
export interface ApiTokenExpirationBounds {
  min_date: string;
  max_date: string;
  default_date: string;
}
