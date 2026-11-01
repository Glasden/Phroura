`scripts/build-helpers.sh` 将 `glaterm-linux-amd64`、`glaterm-linux-arm64`
放在这里，供终端内嵌。二进制由 .gitignore 忽略。
没有这些产物时终端仍能编译和测试，但只能检查服务器已有的 helper，不会部署。
