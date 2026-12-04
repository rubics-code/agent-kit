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

const findVariantsQuery = `query FindVariants($query: String!) {
  productVariants(first: 2, query: $query) {
    nodes { id displayName sku inventoryItem { id } }
  }
}`

const variantByIDQuery = `query VariantByID($id: ID!) {
  productVariant(id: $id) { id displayName sku inventoryItem { id } }
}`

const variantStockQuery = `query VariantStock($id: ID!, $locationId: ID!) {
  productVariant(id: $id) {
    id
    inventoryItem {
      id tracked
      inventoryLevel(locationId: $locationId) {
        quantities(names: ["available"]) { name quantity }
      }
    }
  }
}`

const setStockMutation = `mutation SetStock($input: InventorySetQuantitiesInput!, $key: String!) {
  inventorySetQuantities(input: $input) @idempotent(key: $key) {
    inventoryAdjustmentGroup { reason }
    userErrors { code field message }
  }
}`

const adjustStockMutation = `mutation AdjustStock($input: InventoryAdjustQuantitiesInput!, $key: String!) {
  inventoryAdjustQuantities(input: $input) @idempotent(key: $key) {
    inventoryAdjustmentGroup { reason }
    userErrors { code field message }
  }
}`

const createProductMutation = `mutation CreateProduct($input: ProductSetInput!, $key: String!) {
  productSet(synchronous: true, input: $input) @idempotent(key: $key) {
    product { id title handle status }
    userErrors { code field message }
  }
}`

const publicationsQuery = `query Publications {
  publications(first: 20) {
    nodes { id catalog { title } }
  }
}`

const productByIDQuery = `query ProductByID($id: ID!) {
  product(id: $id) { id title status }
}`

const activateProductMutation = `mutation ActivateProduct($product: ProductUpdateInput!) {
  productUpdate(product: $product) {
    product { id status }
    userErrors { field message }
  }
}`

const publishMutation = `mutation Publish($id: ID!, $input: [PublicationInput!]!) {
  publishablePublish(id: $id, input: $input) {
    userErrors { field message }
  }
}`

const definitionQuery = `query Definition($type: String!) {
  metaobjectDefinitionByType(type: $type) {
    name
    fieldDefinitions { key name required description type { name } validations { name value } }
  }
}`

const metaobjectsQuery = `query Metaobjects($type: String!, $first: Int!) {
  metaobjects(type: $type, first: $first) {
    nodes { id handle displayName capabilities { publishable { status } } fields { key value } }
  }
}`

const metaobjectByIDQuery = `query MetaobjectByID($id: ID!) {
  metaobject(id: $id) { id handle type displayName capabilities { publishable { status } } }
}`

const createMetaobjectMutation = `mutation CreateMetaobject($metaobject: MetaobjectCreateInput!) {
  metaobjectCreate(metaobject: $metaobject) {
    metaobject { id handle displayName }
    userErrors { code field message }
  }
}`

const publishMetaobjectMutation = `mutation UpdateMetaobject($id: ID!, $metaobject: MetaobjectUpdateInput!) {
  metaobjectUpdate(id: $id, metaobject: $metaobject) {
    metaobject { id handle }
    userErrors { code field message }
  }
}`

const metaobjectByHandleQuery = `query MetaobjectByHandle($type: String!, $handle: String!) {
  metaobjectByHandle(handle: {type: $type, handle: $handle}) { id handle type displayName capabilities { publishable { status } } }
}`

const productsByTitleQuery = `query ProductsByTitle($query: String!) {
  products(first: 5, query: $query) { nodes { id title handle status } }
}`
