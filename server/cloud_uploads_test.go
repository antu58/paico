package main

import "testing"

func TestCloudFileRefs(t *testing.T) {
	path := "/uploads/" + id() + "/x.txt"
	cloud := localFileRef{NodeID: "cloud", Name: "x.txt", Path: path}
	desk := cloud
	desk.NodeID = "desk"
	asInput := func(refs ...localFileRef) input { return input{"local_files": mustJSON(refs)} }
	refs := parseLocalFiles(asInput(cloud, desk, cloud))
	if len(refs) != 2 || refs[0].DeviceName != cloudName || refs[0].NodeID != "cloud" || chatIntentHash("", "queue", nil, input{}, refs) == chatIntentHash("", "queue", nil, input{}, refs[1:]) {
		t.Fatal(refs)
	}
	for _, path := range []string{"/etc/passwd", "/uploads/../x.txt", "/uploads/" + id() + "/../x.txt", path + "\n", path + `\..\x.txt`, path + "/", path + "\x00"} {
		bad := cloud
		bad.Path = path
		assertBadLocalFiles(t, asInput(bad))
	}
	cloud.IsDirectory = true
	assertBadLocalFiles(t, asInput(cloud))
}
