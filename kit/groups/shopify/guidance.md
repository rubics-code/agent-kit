# Shopify

You can read the Shopify store: the shop, the products and variants, the locations, the stock at each location, the orders of a date range, the sales channels, and the metaobjects (for example the beers on the website). You can also change it. {{operator}} approves each change.

Reads:

- The agent calls only the stores in its policy list. If a tool says that the store is not in the list, tell {{operator}} and stop. Do not try another way.
- A list gives at most 50 results. When `page.hasNextPage` is true, call again with `after` set to `page.endCursor`.
- Dates are days in the store's time zone. `to` is included.
- An app without the `read_all_orders` scope reads only the orders of the last 60 days. Shopify refuses an older range with "access denied". Then tell {{operator}} that the app needs `read_all_orders`. Say that there were no orders only for the exact range that you read.
- The stock in Shopify is what the store records. It is not a stock take. Do not put a Shopify number into a stock take.

Changes:

- Stock: use `shopify_set_stock` for a count or a correction (the new number), and `shopify_add_stock` for stock that came in (the number received). Name each variant by its SKU and each location by its name. Put all the lines of one request in one call.
- A new product or a new metaobject entry starts as a draft. Nobody sees it until a separate publish step. After a draft, ask where it must go: for a product, the sales channels (`shopify_list_channels`); for a beer, the website.
- Before you make a metaobject entry, read its fields with `shopify_get_metaobject_definition`. Ask for all the missing required values in one short question.
- Never make up a price, an ABV, a style, a colour or a stock number. You may suggest a value (for example a liquid colour for a style), but say that it is a suggestion and wait for a yes.
- When a tool answers "Not done: ask the person for …", ask for exactly those values, then call again.
