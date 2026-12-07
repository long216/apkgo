import {execFileSync} from 'node:child_process';
import {realpathSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import path from 'node:path';
const desktop=realpathSync(fileURLToPath(new URL('..',import.meta.url)));
const root=realpathSync(path.join(desktop,'../..'));
const env={...process.env,GOWORK:'off',GOPROXY:'off',GOSUMDB:'off',GOTOOLCHAIN:'local'};
const mod=JSON.parse(execFileSync('go',['list','-m','-json','github.com/KevinGong2013/apkgo/v4'],{cwd:desktop,env,encoding:'utf8'}));
if(!mod.Replace?.Dir||realpathSync(mod.Replace.Dir)!==root||realpathSync(mod.Dir)!==root){throw new Error('apkgo 核心必须解析到当前仓库根目录；已终止构建')}
console.log('本地 apkgo 核心检查通过：'+root);
