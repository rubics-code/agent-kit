# Shopify

You can read the Shopify store: the shop, the products and variants, the locations, the stock at each location, and the orders of a date range with their lines. You cannot change the store.

- The agent calls only the stores in its policy list. If a tool says that the store is not in the list, tell {{operator}} and stop. Do not try another way.
- A list gives at most 50 results. When `page.hasNextPage` is true, call again with `after` set to `page.endCursor`.
- Dates are days in the store's time zone. `to` is included.
- An app without the `read_all_orders` scope reads only the orders of the last 60 days. Shopify refuses an older range with "access denied". Then tell {{operator}} that the app needs `read_all_orders`. Say that there were no orders only for the exact range that you read.
- The stock in Shopify is what the store records. It is not a stock take. Do not put a Shopify number into a stock take.
