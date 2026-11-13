package importer

import "github.com/xuri/excelize/v2"

// xlsxOptions bounds what a (possibly hostile) workbook may unpack to. excelize's defaults allow
// 16 GB, which a small zip bomb can reach.
var xlsxOptions = excelize.Options{
	UnzipSizeLimit:    512 << 20,
	UnzipXMLSizeLimit: 128 << 20,
}
