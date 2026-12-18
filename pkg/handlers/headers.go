package handlers

import "github.com/gofiber/fiber/v3"

// FilterHeader is the JSON body of the Murdr-Filter (or legacy Tiga-Filter)
// request header that list endpoints accept.
type FilterHeader struct {
	SearchTerm string `json:"search_term"`
}

// PaginationHeader is the JSON body of the Murdr-Pagination (or legacy
// Tiga-Pagination) request header that list endpoints accept.
type PaginationHeader struct {
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
	SortBy    string `json:"sort_by"`
	SortOrder string `json:"sort_order"`
}

func getFilterHeader(c fiber.Ctx) string {
	if v := c.Get("Murdr-Filter"); v != "" {
		return v
	}
	return c.Get("Tiga-Filter")
}

func getPaginationHeader(c fiber.Ctx) string {
	if v := c.Get("Murdr-Pagination"); v != "" {
		return v
	}
	return c.Get("Tiga-Pagination")
}
