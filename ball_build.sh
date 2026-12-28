#!/bin/bash

log() {
    local level=$1
    local message=$2
    printf "[%s] %s\n" "$level" "$message"
}

clean_dirs() {
    # 根目录 dist 是 go:embed 的前端嵌入源目录
    log "INFO" "清理根目录 dist（go:embed 嵌入目录）..."
    rm -rf dist
    mkdir -p dist
    log "INFO" "清理 qapp 的 current/last/dist/log 及旧版平铺文件..."
    rm -rf qapp/current qapp/last qapp/dist qapp/log
    rm -f qapp/appQuasar.exe qapp/ffmpeg.exe qapp/ffplay.exe
    mkdir -p qapp/current
}

build_frontend() {
    log "INFO" "开始打包前端文件..."
    cd frontend || { log "ERROR" "无法进入 frontend 目录"; exit 1; }
    if [ ! -d "node_modules" ]; then
        log "INFO" "安装前端依赖..."
        if ! yarn install; then
            log "ERROR" "依赖安装失败"
            exit 1
        fi
    fi
    if ! yarn build; then
        log "ERROR" "前端文件打包失败"
        exit 1
    fi
    log "INFO" "打包完成，开始复制前端文件到 dist（嵌入源）与 qapp/current/dist"
    cp -R dist/spa/* ../dist || { log "ERROR" "复制前端文件到 dist 失败"; exit 1; }
    mkdir -p ../qapp/current/dist || { log "ERROR" "创建 qapp/current/dist 目录失败"; exit 1; }
    cp -R dist/spa/* ../qapp/current/dist || { log "ERROR" "复制前端文件到 qapp/current/dist 失败"; exit 1; }
    cd .. || { log "ERROR" "无法返回上级目录"; exit 1; }
}

build_go_app() {
    log "INFO" "开始打包 Go 应用..."
    if [ ! -d "dist" ]; then
        log "ERROR" "dist 目录不存在，请先执行前端打包"
        exit 1
    fi
    mkdir -p qapp/current || { log "ERROR" "创建 qapp/current 目录失败"; exit 1; }
    if ! go build -o qapp/current/appQuasar.exe -ldflags "-H=windowsgui -s -w" -tags=prod; then
        log "ERROR" "业务进程 appQuasar.exe 打包失败"
        exit 1
    fi
    if ! go build -o qapp/appstart.exe -ldflags "-H=windowsgui -s -w" ./cmd/appstart; then
        log "ERROR" "启动器 appstart.exe 打包失败"
        exit 1
    fi
    # 配套工具放入版本目录 current（与前端/后端一起随版本备份与恢复）
    if [ -f ffmpeg.exe ]; then
        cp -f ffmpeg.exe qapp/current/ffmpeg.exe || { log "ERROR" "复制 ffmpeg.exe 失败"; exit 1; }
    fi
    if [ -f ffplay.exe ]; then
        cp -f ffplay.exe qapp/current/ffplay.exe || { log "ERROR" "复制 ffplay.exe 失败"; exit 1; }
    fi
    log "INFO" "Go 应用打包完成（qapp/appstart.exe + qapp/current/appQuasar.exe）"
}

log "INFO" "开始打包流程..."

clean_dirs

build_frontend

build_go_app

log "INFO" "打包流程完成！生成目录：qapp/appstart.exe、qapp/current/（appQuasar.exe、dist、ffmpeg 等）"
