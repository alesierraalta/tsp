# Catalog search

`search(items, query, filters)` answers the ids of the items that match the query, best first. An item matches when
a word of the query appears in its title or its description; a title match ranks above a description match, and ties
go to the cheaper item. The ranking is tuned by the merchandising team, so no expected order is written down for an
arbitrary query.

Filters only narrow: `inStock` keeps items with stock, `maxPrice` keeps items at or below the price, and `category`
keeps one category. **Adding a filter never returns an item the same search without it would not return**, and the
order of the remaining items does not change.

This package is a library: it ships no command, no route and no build artefact. The rules read no time zone, locale,
platform or runtime version, and no recorded output from a previous release is shipped for this module.

Run: `node --test`.
