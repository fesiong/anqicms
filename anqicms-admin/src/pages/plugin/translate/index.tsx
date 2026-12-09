import { PageContainer } from '@ant-design/pro-components';
import React from 'react';
import TranslateSetting from './components/setting';

/**
 * 兼容旧路由 /plugin/system/translate 的独立页面。
 * 主入口已移到「设置 → AI统一配置 → 翻译配置」tab，
 * 这里保留页面只为旧书签与管理员权限 key 继续可用。
 */
const PluginTranslate: React.FC<any> = () => {
  return (
    <PageContainer>
      <TranslateSetting />
    </PageContainer>
  );
};

export default PluginTranslate;
