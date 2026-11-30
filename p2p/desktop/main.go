package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"unsafe"

	"noaHandler/p2p/core"
)

var manager = core.NewManager()

func jsonResult(ok bool, value, errMsg string) *C.char {
	payload, _ := json.Marshal(map[string]interface{}{
		"ok": ok, "value": value, "error": errMsg,
	})
	return C.CString(string(payload))
}

func goString(ptr *C.char) string {
	if ptr == nil {
		return ""
	}
	return C.GoString(ptr)
}

//export NoaP2PStart
func NoaP2PStart(token, apiURL, deviceID, deviceName, musicDir *C.char) *C.char {
	err := manager.Start(goString(token), goString(apiURL), goString(deviceID), goString(deviceName), goString(musicDir))
	if err != nil {
		return jsonResult(false, "", err.Error())
	}
	return jsonResult(true, "", "")
}

//export NoaP2PSetAllowedMD5sJSON
func NoaP2PSetAllowedMD5sJSON(md5JSON *C.char) *C.char {
	var md5s []string
	if err := json.Unmarshal([]byte(goString(md5JSON)), &md5s); err != nil {
		return jsonResult(false, "", err.Error())
	}
	manager.SetAllowedMD5s(md5s)
	return jsonResult(true, "", "")
}

//export NoaP2PRequestFile
func NoaP2PRequestFile(fileMD5, destDir *C.char) *C.char {
	path, err := manager.RequestFile(goString(fileMD5), goString(destDir))
	if err != nil {
		return jsonResult(false, "", err.Error())
	}
	return jsonResult(true, path, "")
}

//export NoaP2PStatus
func NoaP2PStatus() *C.char {
	return C.CString(manager.StatusJSON())
}

//export NoaP2PStop
func NoaP2PStop() {
	_ = manager.Stop()
}

//export NoaP2PFree
func NoaP2PFree(ptr unsafe.Pointer) {
	C.free(ptr)
}

func main() {}
