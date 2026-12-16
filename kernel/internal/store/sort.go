package store

import "sort"

func sortDocs(docs []Doc) {
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].Sort != docs[j].Sort {
			return docs[i].Sort < docs[j].Sort
		}
		return docs[i].ID < docs[j].ID
	})
}
