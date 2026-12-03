package shopify

// The operations. Each one was checked against the Admin API schema of
// APIVersion. Keep the operation names: the fake answers by name.

const shopQuery = `query Shop {
  shop { name myshopifyDomain ianaTimezone currencyCode }
}`

const productsQuery = `query Products($first: Int!, $after: String, $query: String) {
  products(first: $first, after: $after, query: $query, sortKey: TITLE) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id title handle status productType vendor tags
      variants(first: 50) {
        nodes { id title sku price inventoryQuantity }
      }
    }
  }
}`

const locationsQuery = `query Locations {
  locations(first: 50) {
    nodes { id name isActive }
  }
}`

const inventoryQuery = `query Inventory($first: Int!, $after: String, $query: String) {
  productVariants(first: $first, after: $after, query: $query) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id title sku displayName
      inventoryItem {
        tracked
        inventoryLevels(first: 20) {
          nodes {
            location { name }
            quantities(names: ["available", "on_hand", "committed"]) { name quantity }
          }
        }
      }
    }
  }
}`

const ordersQuery = `query Orders($first: Int!, $after: String, $query: String) {
  orders(first: $first, after: $after, query: $query, sortKey: CREATED_AT) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id name createdAt sourceName cancelledAt displayFinancialStatus
      retailLocation { name }
      totalPriceSet { shopMoney { amount currencyCode } }
      lineItems(first: 100) {
        nodes {
          title variantTitle sku quantity currentQuantity
          variant { id }
          originalTotalSet { shopMoney { amount currencyCode } }
        }
      }
    }
  }
}`
