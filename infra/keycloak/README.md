<!-- coderabbit-ai-generated:v1 -->

# Keycloak for protected Core Go routes

Send the Keycloak access token as `Authorization: Bearer <token>`. Configure `KEYCLOAK_ISSUER_URL` to match the token's issuer exactly, and make the realm's signing keys reachable from Go at `KEYCLOAK_JWKS_URL`. Use HTTPS outside local development.

Configure the Keycloak client to include the API audience (`KEYCLOAK_API_AUDIENCE`, default `accmis-core-go-api`) in its RS256 access tokens. On routes that require a role, the token must contain exactly one recognized ACCMIS role in `realm_access.roles`; Keycloak's built-in roles do not count. Routes that require MFA read the signed `acr` claim and expect `mfa`. The checked-in realm import is empty, so provision the realm and client mappings before using these routes.
