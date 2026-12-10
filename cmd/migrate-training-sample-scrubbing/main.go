package main

import (
	"flag"
	"fmt"
	"os"

	"main/internal/shared/appdir"
)

func main() {
	dataRoot := flag.String("data-root", appdir.DefaultRoot(), "ImageFunnel 数据目录；默认与服务器相同的解析规则")
	whatIf := flag.Bool("whatif", false, "只输出将改动的记录数与字段数，不修改任何文件")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "迁移已有训练样本归档的标识脱敏格式。运行前必须先停止 ImageFunnel 应用。")
		flag.PrintDefaults()
	}
	flag.Parse()

	recordsChanged, fieldsChanged, err := migrate(*dataRoot, *whatIf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "migration failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("records=%d fields=%d\n", recordsChanged, fieldsChanged)
}
