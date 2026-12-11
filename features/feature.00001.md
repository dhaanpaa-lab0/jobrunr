Feature: Add support for (OIDC authentication, Shared static password authentication, or no authentication)

In order to add secure access to this tool please do the following:

Common requirements:
- roles (admin, operator, viewer);
    - Admin: allows for everything including managing, configuring new tool types, and other server configuration tasks
    - Operator: allow for submitting and viewing history as well as managing the output files
    - Viewer: only allows for viewing history
- sessions with CSRF protection;
- a submitted_by field on each job;
- Ability to configure authnetication from the web ui
- For job submission via api allow for submiting using either a job password, If configured for shared static password the operator password, or a jwt


OIDC Authentication Type:
There should be the ability to configure OIDC mappings
- ROLE_TYPE for what the role claim type to use
- ROLE_ADMIN is what role to use for admin that is returned from OIDC
- ROLE_OPERATOR is what role to use for operator that is returned from OIDC
- ROLE_VIEWER is what role to use for viewer that is returned from OIDC
- the authorization-code flow with PKCE;
- ability to use the .well_known endpoint on a oidc endpoint for adding the necessary configuration as needed

Shared Static Password authentication:
- all passwords need to be encrypted with bcrypt

