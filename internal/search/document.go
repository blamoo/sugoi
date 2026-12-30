package search

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/blamoo/sugoi/internal/metadata"
)

// RandomPoolSize is the number of random sort keys stored per document; a
// random search sorts by one of them ("random.<n>"). They are fixed-width
// strings, not numbers: Bleve indexes a number as 16 terms (for range queries),
// and those unique terms used to be most of the index.
const RandomPoolSize = 10

// Keywords are the untokenized copies of KeywordFields.
type Keywords struct {
	CollectionKw string               `json:"collection_kw"`
	TagsKw       metadata.StringArray `json:"tags_kw"`
	ArtistKw     metadata.StringArray `json:"artist_kw"`
	ParodyKw     metadata.StringArray `json:"parody_kw"`
	MagazineKw   metadata.StringArray `json:"magazine_kw"`
}

// SortKeys are lowercased, untokenized copies of text fields to sort by.
// Sorting by an analyzed field sorts by its word tokens, not the whole value
// ("Col Zulu" vs "Col Banana" compare by whichever token Bleve picks).
type SortKeys struct {
	TitleSort      string `json:"title_sort"`
	CollectionSort string `json:"collection_sort"`
}

// Document is what gets indexed for one item.
type Document struct {
	metadata.Static
	metadata.Dynamic
	Keywords
	SortKeys
	Random map[string]string    `json:"random,omitempty"`
	Url    metadata.StringArray `json:"url,omitempty"`
}

// NewDocument builds the indexed document from an item's metadata (with
// placeholders already filled in).
func NewDocument(static metadata.Static, dynamic metadata.Dynamic) Document {
	doc := Document{Static: static, Dynamic: dynamic}

	doc.Random = make(map[string]string, RandomPoolSize)
	for i := range RandomPoolSize {
		doc.Random[strconv.Itoa(i)] = fmt.Sprintf("%08x", rand.Uint32())
	}

	doc.Url = append(doc.Url, doc.Urls...)

	doc.CollectionKw = doc.Collection
	doc.TagsKw = doc.Tags
	doc.ArtistKw = doc.Artist
	doc.ParodyKw = doc.Parody
	doc.MagazineKw = doc.Magazine

	doc.TitleSort = strings.ToLower(doc.Title)
	doc.CollectionSort = strings.ToLower(doc.Collection)

	return doc
}
