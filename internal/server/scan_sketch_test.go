package server

import "testing"

func TestNovelStudioSketchSnapshots(t *testing.T) {
	j := novelAssetScanJob{}
	j.showExtraction("第一章", []*scanExtractWindowResult{{Characters: []scanExtractEntity{{Name: "书生", Clues: "青衫"}}, Props: []scanExtractSimple{{Name: "书卷"}}, Scenes: []scanExtractSimple{{Name: "书院"}}}}, true)
	before := j.Sketches
	j.publishSketches([]scanSketch{{Kind: "角色", Name: "书生", Detail: "青衫白帽", Done: true}})
	if len(j.Sketches) != 3 || !j.Sketches[0].Done || !before[0].Cached || before[0].Detail != "青衫" || before[0].Chapter != "第一章" {
		t.Fatal(j.Sketches, before)
	}
}
