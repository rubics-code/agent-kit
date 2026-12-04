package fakes

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func itemID(i, j int) string { return "gid://shopify/InventoryItem/" + strconv.Itoa((i+1)*100+j+1) }

func (f *Shopify) locationID(name string) string {
	return "gid://shopify/Location/" + strconv.Itoa(slices.Index(f.Locations, name)+1)
}

func (f *Shopify) locationName(id string) string {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "gid://shopify/Location/"))
	if n < 1 || n > len(f.Locations) {
		return ""
	}
	return f.Locations[n-1]
}

// byNumber finds a variant by the number in a variant or inventory item ID.
func (f *Shopify) byNumber(id string) (int, int, bool) {
	n, err := strconv.Atoi(id[strings.LastIndex(id, "/")+1:])
	if err != nil {
		return 0, 0, false
	}
	i, j := n/100-1, n%100-1
	if i < 0 || i >= len(f.Products) || j < 0 || j >= len(f.Products[i].Variants) {
		return 0, 0, false
	}
	return i, j, true
}

func (f *Shopify) variantNode(i, j int) map[string]any {
	p, v := f.Products[i], f.Products[i].Variants[j]
	return map[string]any{"id": variantID(i, j), "displayName": p.Title + " - " + v.Title, "sku": v.SKU, "inventoryItem": map[string]any{"id": itemID(i, j)}}
}

func data(w http.ResponseWriter, d map[string]any) { send(w, 200, map[string]any{"data": d}) }

func uerr(msg string) []any {
	return []any{map[string]any{"code": "INVALID", "field": []string{"input"}, "message": msg}}
}

var skuQuery = regexp.MustCompile(`^sku:"?([^"]+)"?$`)

// write answers the operations that change the store, and their reads.
func (f *Shopify) write(w http.ResponseWriter, op string, vars map[string]any) bool {
	str := func(k string) string { s, _ := vars[k].(string); return s }
	switch op {
	case "FindVariants":
		m := skuQuery.FindStringSubmatch(str("query"))
		nodes := []any{}
		for i, p := range f.Products {
			for j, v := range p.Variants {
				if m != nil && strings.EqualFold(v.SKU, m[1]) {
					nodes = append(nodes, f.variantNode(i, j))
				}
			}
		}
		data(w, map[string]any{"productVariants": map[string]any{"nodes": nodes}})
	case "VariantByID":
		var v any
		if i, j, ok := f.byNumber(str("id")); ok {
			v = f.variantNode(i, j)
		}
		data(w, map[string]any{"productVariant": v})
	case "VariantStock":
		i, j, ok := f.byNumber(str("id"))
		if !ok {
			data(w, map[string]any{"productVariant": nil})
			break
		}
		v := f.Products[i].Variants[j]
		var level any
		if q, ok := v.Stock[f.locationName(str("locationId"))]; ok {
			level = map[string]any{"quantities": []any{map[string]any{"name": "available", "quantity": q}}}
		}
		data(w, map[string]any{"productVariant": map[string]any{"id": variantID(i, j), "inventoryItem": map[string]any{"id": itemID(i, j), "tracked": !v.Untracked, "inventoryLevel": level}}})
	case "SetStock", "AdjustStock":
		in, _ := vars["input"].(map[string]any)
		listKey, field, out := "quantities", "quantity", "inventorySetQuantities"
		if op == "AdjustStock" {
			listKey, field, out = "changes", "delta", "inventoryAdjustQuantities"
		}
		lines, _ := in[listKey].([]any)
		// Check each line first: Shopify changes all lines or none.
		type change struct {
			i, j int
			loc  string
			to   int
		}
		var cs []change
		for _, l := range lines {
			m, _ := l.(map[string]any)
			itemS, _ := m["inventoryItemId"].(string)
			locS, _ := m["locationId"].(string)
			i, j, ok := f.byNumber(itemS)
			loc := f.locationName(locS)
			if !ok || loc == "" {
				data(w, map[string]any{out: map[string]any{"inventoryAdjustmentGroup": nil, "userErrors": uerr("unknown item or location")}})
				return true
			}
			from, _ := m["changeFromQuantity"].(float64)
			n, _ := m[field].(float64)
			cur := f.Products[i].Variants[j].Stock[loc]
			if int(from) != cur {
				data(w, map[string]any{out: map[string]any{"inventoryAdjustmentGroup": nil, "userErrors": []any{map[string]any{"code": "CHANGE_FROM_QUANTITY_STALE", "field": []string{"input"}, "message": "The quantity has changed since the request."}}}})
				return true
			}
			to := int(n)
			if op == "AdjustStock" {
				to = cur + int(n)
			}
			cs = append(cs, change{i, j, loc, to})
		}
		for _, c := range cs {
			f.Products[c.i].Variants[c.j].Stock[c.loc] = c.to
		}
		f.add(op, map[string]any{"input": in, "key": vars["key"]})
		data(w, map[string]any{out: map[string]any{"inventoryAdjustmentGroup": map[string]any{"reason": in["reason"]}, "userErrors": []any{}}})
	case "CreateProduct":
		in, _ := vars["input"].(map[string]any)
		p := ShopifyProduct{Status: "DRAFT"}
		p.Title, _ = in["title"].(string)
		p.ProductType, _ = in["productType"].(string)
		p.Handle = strings.ReplaceAll(strings.ToLower(p.Title), " ", "-")
		vs, _ := in["variants"].([]any)
		for _, x := range vs {
			m, _ := x.(map[string]any)
			ov, _ := m["optionValues"].([]any)
			o, _ := ov[0].(map[string]any)
			v := ShopifyVariant{Stock: map[string]int{}}
			v.Title, _ = o["name"].(string)
			v.Price, _ = m["price"].(string)
			v.SKU, _ = m["sku"].(string)
			item, _ := m["inventoryItem"].(map[string]any)
			v.Untracked = item["tracked"] != true
			qs, _ := m["inventoryQuantities"].([]any)
			for _, q := range qs {
				qm, _ := q.(map[string]any)
				loc, _ := qm["locationId"].(string)
				n, _ := qm["quantity"].(float64)
				v.Stock[f.locationName(loc)] = int(n)
			}
			p.Variants = append(p.Variants, v)
		}
		f.Products = append(f.Products, p)
		f.add(op, map[string]any{"input": in})
		id := "gid://shopify/Product/" + strconv.Itoa(len(f.Products))
		data(w, map[string]any{"productSet": map[string]any{"product": map[string]any{"id": id, "title": p.Title, "handle": p.Handle, "status": p.Status}, "userErrors": []any{}}})
	case "Publications":
		nodes := []any{}
		for i, c := range f.Channels {
			nodes = append(nodes, map[string]any{"id": "gid://shopify/Publication/" + strconv.Itoa(i+1), "catalog": map[string]any{"title": c}})
		}
		data(w, map[string]any{"publications": map[string]any{"nodes": nodes}})
	case "ProductByID":
		n, _ := strconv.Atoi(strings.TrimPrefix(str("id"), "gid://shopify/Product/"))
		var p any
		if n >= 1 && n <= len(f.Products) {
			p = map[string]any{"id": str("id"), "title": f.Products[n-1].Title, "status": f.Products[n-1].Status}
		}
		data(w, map[string]any{"product": p})
	case "ActivateProduct":
		in, _ := vars["product"].(map[string]any)
		id, _ := in["id"].(string)
		n, _ := strconv.Atoi(strings.TrimPrefix(id, "gid://shopify/Product/"))
		f.Products[n-1].Status, _ = in["status"].(string)
		f.add(op, map[string]any{"id": id, "status": in["status"]})
		data(w, map[string]any{"productUpdate": map[string]any{"product": map[string]any{"id": id, "status": in["status"]}, "userErrors": []any{}}})
	case "Publish":
		n, _ := strconv.Atoi(strings.TrimPrefix(str("id"), "gid://shopify/Product/"))
		in, _ := vars["input"].([]any)
		var names []string
		for _, x := range in {
			m, _ := x.(map[string]any)
			pid, _ := m["publicationId"].(string)
			k, _ := strconv.Atoi(strings.TrimPrefix(pid, "gid://shopify/Publication/"))
			names = append(names, f.Channels[k-1])
		}
		f.Products[n-1].Channels = append(f.Products[n-1].Channels, names...)
		f.add(op, map[string]any{"id": str("id"), "channels": names})
		data(w, map[string]any{"publishablePublish": map[string]any{"userErrors": []any{}}})
	case "Definition":
		fields, ok := f.Definitions[str("type")]
		if !ok {
			data(w, map[string]any{"metaobjectDefinitionByType": nil})
			break
		}
		fs := []any{}
		for _, fd := range fields {
			var vs []any
			if len(fd.Choices) > 0 {
				b, _ := json.Marshal(fd.Choices)
				vs = append(vs, map[string]any{"name": "choices", "value": string(b)})
			}
			if fd.Min != "" {
				vs = append(vs, map[string]any{"name": "min", "value": fd.Min})
			}
			if fd.Max != "" {
				vs = append(vs, map[string]any{"name": "max", "value": fd.Max})
			}
			fs = append(fs, map[string]any{"key": fd.Key, "name": fd.Name, "required": fd.Required, "description": "", "type": map[string]any{"name": fd.Type}, "validations": vs})
		}
		data(w, map[string]any{"metaobjectDefinitionByType": map[string]any{"name": f.Names[str("type")], "fieldDefinitions": fs}})
	case "Metaobjects":
		nodes := []any{}
		for i, m := range f.Metaobjects {
			if m.Type == str("type") {
				nodes = append(nodes, f.metaobjectNode(i))
			}
		}
		data(w, map[string]any{"metaobjects": map[string]any{"nodes": nodes}})
	case "MetaobjectByHandle":
		var m any
		for i, o := range f.Metaobjects {
			if o.Type == str("type") && o.Handle == str("handle") {
				m = f.metaobjectNode(i)
			}
		}
		data(w, map[string]any{"metaobjectByHandle": m})
	case "ProductsByTitle":
		q := strings.Trim(strings.TrimPrefix(str("query"), "title:"), `"`)
		nodes := []any{}
		for i, p := range f.Products {
			if strings.EqualFold(p.Title, q) {
				nodes = append(nodes, map[string]any{"id": "gid://shopify/Product/" + strconv.Itoa(i+1), "title": p.Title, "handle": p.Handle, "status": p.Status})
			}
		}
		data(w, map[string]any{"products": map[string]any{"nodes": nodes}})
	case "MetaobjectByID":
		var m any
		if i, ok := f.metaobjectIndex(str("id")); ok {
			m = f.metaobjectNode(i)
		}
		data(w, map[string]any{"metaobject": m})
	case "CreateMetaobject":
		in, _ := vars["metaobject"].(map[string]any)
		m := ShopifyMetaobject{Status: "DRAFT", Fields: map[string]string{}}
		m.Type, _ = in["type"].(string)
		m.Handle, _ = in["handle"].(string)
		fs, _ := in["fields"].([]any)
		for _, x := range fs {
			fm, _ := x.(map[string]any)
			k, _ := fm["key"].(string)
			v, _ := fm["value"].(string)
			m.Fields[k] = v
		}
		if m.Handle == "" {
			m.Handle = strings.ReplaceAll(strings.ToLower(m.Fields["name"]), " ", "-")
		}
		for _, o := range f.Metaobjects {
			if o.Type == m.Type && o.Handle == m.Handle {
				data(w, map[string]any{"metaobjectCreate": map[string]any{"metaobject": nil, "userErrors": []any{map[string]any{"code": "TAKEN", "field": []string{"handle"}, "message": "Handle has already been taken"}}}})
				return true
			}
		}
		f.Metaobjects = append(f.Metaobjects, m)
		f.add(op, map[string]any{"type": m.Type, "handle": m.Handle, "fields": m.Fields, "status": "DRAFT"})
		data(w, map[string]any{"metaobjectCreate": map[string]any{"metaobject": f.metaobjectNode(len(f.Metaobjects) - 1), "userErrors": []any{}}})
	case "UpdateMetaobject":
		i, ok := f.metaobjectIndex(str("id"))
		if !ok {
			data(w, map[string]any{"metaobjectUpdate": map[string]any{"metaobject": nil, "userErrors": uerr("not found")}})
			break
		}
		f.Metaobjects[i].Status = "ACTIVE"
		f.add(op, map[string]any{"id": str("id"), "status": "ACTIVE"})
		data(w, map[string]any{"metaobjectUpdate": map[string]any{"metaobject": f.metaobjectNode(i), "userErrors": []any{}}})
	default:
		return false
	}
	return true
}

func (f *Shopify) metaobjectIndex(id string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "gid://shopify/Metaobject/"))
	if err != nil || n < 1 || n > len(f.Metaobjects) {
		return 0, false
	}
	return n - 1, true
}

func (f *Shopify) metaobjectNode(i int) map[string]any {
	m := f.Metaobjects[i]
	keys := make([]string, 0, len(m.Fields))
	for k := range m.Fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	fs := []any{}
	for _, k := range keys {
		fs = append(fs, map[string]any{"key": k, "value": m.Fields[k]})
	}
	return map[string]any{"id": "gid://shopify/Metaobject/" + strconv.Itoa(i+1), "handle": m.Handle, "type": m.Type, "displayName": m.Fields["name"],
		"capabilities": map[string]any{"publishable": map[string]any{"status": m.Status}}, "fields": fs}
}
