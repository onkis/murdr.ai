package static

import "embed"

//go:embed files/*
var EmbedStaticDir embed.FS
