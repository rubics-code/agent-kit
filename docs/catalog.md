# The tool catalog

<!-- The command `go run ./cmd/kit catalog > docs/catalog.md` writes this file. Do not change it by hand. -->

This list gives each tool group of the Kit, and each tool with its access and the scopes that a caller needs. An agent can replace the scopes of a tool with `run.Config.ToolScopes`. A person must approve each tool that has "yes" in the Approval column.

| Group | Id | Tools |
| --- | --- | --- |
| [Cloudflare DNS](#cloudflare) | `cloudflare` | 2 |
| [Infisical](#infisical) | `infisical` | 3 |
| [MXroute](#mxroute) | `mxroute` | 9 |
| [OpenRouter keys](#openrouter) | `openrouter` | 4 |
| [Cloudflare Registrar](#registrar) | `registrar` | 3 |
| [Shopify](#shopify) | `shopify` | 14 |

<a id="cloudflare"></a>

## Cloudflare DNS (`cloudflare`)

Host: `api.cloudflare.com`.
Keys: `CLOUDFLARE_API_TOKEN`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `cloudflare_list_dns_records` | read | `cloudflare:read` | no |
| `cloudflare_create_dns_record` | write | `cloudflare:write` | yes |

<a id="infisical"></a>

## Infisical (`infisical`)

Host: `infisical`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `infisical_list_folders` | read | `infisical:read` | no |
| `infisical_list_secret_names` | read | `infisical:read` | no |
| `infisical_create_random_secret` | write | `infisical:write` | yes |

<a id="mxroute"></a>

## MXroute (`mxroute`)

Host: `api.mxroute.com`.
Keys: `MXROUTE_SERVER`, `MXROUTE_USERNAME`, `MXROUTE_API_KEY`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `mxroute_list_domains` | read | `mxroute:read` | no |
| `mxroute_list_mailboxes` | read | `mxroute:read` | no |
| `mxroute_list_forwarders` | read | `mxroute:read` | no |
| `mxroute_get_dns_records` | read | `mxroute:read` | no |
| `mxroute_get_verification_record` | read | `mxroute:read` | no |
| `mxroute_add_domain` | write | `mxroute:write` | yes |
| `mxroute_create_mailbox` | write | `mxroute:write` | yes |
| `mxroute_reset_mailbox_password` | write | `mxroute:write` | yes |
| `mxroute_create_forwarder` | write | `mxroute:write` | yes |

<a id="openrouter"></a>

## OpenRouter keys (`openrouter`)

Host: `openrouter.ai`.
Keys: `OPENROUTER_MANAGEMENT_KEY`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `openrouter_get_credits` | read | `openrouter:read` | no |
| `openrouter_list_keys` | read | `openrouter:read` | no |
| `openrouter_create_key` | write | `openrouter:write` | yes |
| `openrouter_update_key` | write | `openrouter:write` | yes |

<a id="registrar"></a>

## Cloudflare Registrar (`registrar`)

Host: `api.cloudflare.com`.
Keys: `CLOUDFLARE_API_TOKEN`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `cloudflare_search_domains` | read | `registrar:read` | no |
| `cloudflare_check_domains` | read | `registrar:read` | no |
| `cloudflare_register_domain` | write | `registrar:write` | yes |

<a id="shopify"></a>

## Shopify (`shopify`)

Keys: `SHOPIFY_STORE`, `SHOPIFY_CLIENT_ID`, `SHOPIFY_CLIENT_SECRET`, `SHOPIFY_ADMIN_TOKEN`.

| Tool | Access | Scopes | Approval |
| --- | --- | --- | --- |
| `shopify_get_shop` | read | `shopify:read` | no |
| `shopify_list_products` | read | `shopify:read` | no |
| `shopify_list_locations` | read | `shopify:read` | no |
| `shopify_get_inventory` | read | `shopify:read` | no |
| `shopify_list_orders` | read | `shopify:read` | no |
| `shopify_list_channels` | read | `shopify:read` | no |
| `shopify_get_metaobject_definition` | read | `shopify:read` | no |
| `shopify_list_metaobjects` | read | `shopify:read` | no |
| `shopify_set_stock` | write | `shopify:write` | yes |
| `shopify_add_stock` | write | `shopify:write` | yes |
| `shopify_create_product` | write | `shopify:write` | yes |
| `shopify_publish_product` | write | `shopify:write` | yes |
| `shopify_create_metaobject` | write | `shopify:write` | yes |
| `shopify_publish_metaobject` | write | `shopify:write` | yes |
