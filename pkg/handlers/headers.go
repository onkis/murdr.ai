package handlers

// TigaFilterHeader is the JSON body of the Tiga-Filter request header that
// list endpoints accept.
type TigaFilterHeader struct {
	SearchTerm string `json:"search_term"`
}

// TigaPaginationHeader is the JSON body of the Tiga-Pagination request header
// that list endpoints accept.
type TigaPaginationHeader struct {
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
	SortBy    string `json:"sort_by"`
	SortOrder string `json:"sort_order"`
}
