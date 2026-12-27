/**
 * umi 默认给 react-router / react-router-dom 加了「指向包目录」的 webpack alias
 * （见 @umijs/preset-umi 的 features/configPlugins，注释是 "mpa don't need to use react-router"）。
 *
 * react-router 7 改用 exports map + 子路径导出，react-router-dom 的入口会
 * `import 'react-router/dom'`；这个请求被目录 alias 接管后变成 `<包目录>/dom`，
 * 解析不到文件，构建直接失败：
 *   ERROR in ./node_modules/react-router-dom/dist/index.mjs
 *   Module not found: Can't resolve 'react-router/dom'
 *
 * 本仓库 node_modules 里只有一份 react-router，去掉别名后按 exports map 正常解析即可。
 *
 * ⚠️ 必须改 defaultConfig 而不是 config：umi 用
 * `lodash.merge(defaultConfig, userConfig)` 合成最终配置，用户 config 里的 alias
 * 只会覆盖同名 key，删不掉 umi 默认新增的 key；而 modifyConfig 阶段改的是用户 config，
 * 合并时默认项又会被加回来。
 */
export default (api: any) => {
  api.modifyDefaultConfig((memo: any) => {
    if (memo && memo.alias) {
      delete memo.alias['react-router'];
      delete memo.alias['react-router-dom'];
    }
    return memo;
  });
};
