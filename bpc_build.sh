#!/bin/bash

log() {
    local level=$1
    local message=$2
    printf "[%s] %s\n" "$level" "$message"
}

clean_qapp() {
    log "INFO" "清理 qapp 目录..."
    rm -rf qapp/current qapp/last qapp/dist qapp/log
    rm -f qapp/appQuasar.exe qapp/ffmpeg.exe qapp/ffplay.exe
    mkdir -p qapp/current
}

build_frontend() {
    log "INFO" "开始打包前端文件..."
    cd frontend || { log "ERROR" "无法进入 frontend 目录"; exit 1; }
    if ! yarn build; then
        log "ERROR" "前端文件打包失败"
        exit 1
    fi
    log "INFO" "打包完成，开始复制前端文件到 dist（嵌入源）与 qapp/current/dist"
    rm -rf ../dist || { log "ERROR" "清理 dist 目录失败"; exit 1; }
    mkdir -p ../dist || { log "ERROR" "创建 dist 目录失败"; exit 1; }
    cp -R dist/spa/* ../dist || { log "ERROR" "复制前端文件到 dist 失败"; exit 1; }
    mkdir -p ../qapp/current/dist || { log "ERROR" "创建 qapp/current/dist 目录失败"; exit 1; }
    cp -R dist/spa/* ../qapp/current/dist || { log "ERROR" "复制前端文件到 qapp/current/dist 失败"; exit 1; }
    cd .. || { log "ERROR" "无法返回上级目录"; exit 1; }
}

build_go_app() {
    log "INFO" "开始打包 Go 应用..."
    mkdir -p qapp/current || { log "ERROR" "创建 qapp/current 目录失败"; exit 1; }
    if ! go build -o qapp/current/appQuasar.exe -ldflags "-H=windowsgui -s -w" -tags=prod; then
        log "ERROR" "业务进程 appQuasar.exe 打包失败"
        exit 1
    fi
    if ! go build -o qapp/appstart.exe -ldflags "-H=windowsgui -s -w" ./cmd/appstart; then
        log "ERROR" "启动器 appstart.exe 打包失败"
        exit 1
    fi
    if [ -f ffmpeg.exe ]; then
        cp -f ffmpeg.exe qapp/current/ffmpeg.exe || { log "ERROR" "复制 ffmpeg.exe 失败"; exit 1; }
    fi
    if [ -f ffplay.exe ]; then
        cp -f ffplay.exe qapp/current/ffplay.exe || { log "ERROR" "复制 ffplay.exe 失败"; exit 1; }
    fi
    log "INFO" "Go 应用打包完成（qapp/appstart.exe + qapp/current/appQuasar.exe）"
}

build_electron() {
    log "INFO" "开始打包 Electron..."
    cp -R qapp frontend/src-electron/icons || { log "ERROR" "移动源文件到 Electron 代码目录失败"; exit 1; }
    cd frontend || { log "ERROR" "无法进入 frontend 目录"; exit 1; }
    if ! yarn topc; then
        log "ERROR" "Electron 打包失败"
        exit 1
    fi
    log "INFO" "Electron 打包完成"
    cd .. || { log "ERROR" "无法返回上级目录"; exit 1; }
}

log "INFO" "开始 Electron 打包流程..."

clean_qapp

build_frontend

build_go_app

build_electron

log "INFO" "Electron 打包完成！"
