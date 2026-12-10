package main

import (
	"flag"
	"fmt"
	"os"

	"main/internal/shared/appdir"
)

func main() {
	dataRoot := flag.String("data-root", appdir.DefaultRoot(), "ImageFunnel 数据目录；默认与服务器相同的解析规则")
	apply := flag.Bool("apply", false, "实际写入；缺省只预演并输出将改动的记录数与基线数")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "迁移训练样本归档的 baseline：只保留能证明属于当前筛选的基线。运行前必须先停止 ImageFunnel 应用。")
		flag.PrintDefaults()
	}
	flag.Parse()

	result, err := migrate(*dataRoot, *apply)
	if err != nil {
		fmt.Fprintf(os.Stderr, "migration failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("records=%d baselines=%d\n", result.recordsChanged, result.baselinesRemoved)
}
