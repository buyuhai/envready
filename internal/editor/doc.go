// Package editor 生成 VS Code 配置与练习项目。
//
// 负责：
//   - 根据已解析的编译器绝对路径生成 tasks.json、launch.json、
//     c_cpp_properties.json、settings.json；
//   - 生成按扩展名选择 gcc / g++ 的构建脚本；
//   - 创建 hello.c、hello.cpp、README.txt；
//   - 同名文件备份为 .bak，拒绝根目录、Windows 系统目录与调用方声明的禁止目录。
//
// 不负责：
//   - 查找编译器（app 通过 detect 与 install.LocateCommand 解析）；
//   - 弹文件夹选择框（internal/gui）；
//   - 安装或检测 VS Code 本身，也不修改环境变量。
//
// 关键约束：只写用户选中的文件夹；练习项目要求空目录；已有文件夹模式只写 .vscode/。
package editor
