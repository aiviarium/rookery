import type { SearchFacet } from "./SearchFacet";
import type { SearchHit } from "./SearchHit";

export type SearchResult = { hits: Array<SearchHit>, facets?: Array<SearchFacet>, 
/**
 * More matches follow this page.
 */
more: boolean, };
