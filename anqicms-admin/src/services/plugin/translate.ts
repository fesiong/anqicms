import { get, post } from '../tools';

export async function pluginGetTranslateConfig(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/translate/config',
    params,
    options,
  });
}

export async function pluginTranslateLogs(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/translate/logs',
    params,
    options,
  });
}

export async function pluginSaveTranslateConfig(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/translate/config',
    body,
    options,
  });
}

// 验证当前填写的翻译配置，不落库、不写翻译缓存。
export async function pluginTestTranslateConfig(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/translate/config/test',
    body,
    options,
  });
}

export async function pluginTranslateTextLogs(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/translate/log/texts',
    params,
    options,
  });
}

export async function pluginSaveTranslateTextLog(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/translate/log/text/save',
    body,
    options,
  });
}

export async function pluginDeleteTranslateTextLog(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/translate/log/text/remove',
    body,
    options,
  });
}
