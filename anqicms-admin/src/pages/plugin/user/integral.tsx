import { PageContainer } from '@ant-design/pro-components';
import React, { useState } from 'react';
import PluginUserIntegralLogsTable from './components/integralLogs';

// 用户列表行内“积分记录”会带 ?user_id=xx 跳转过来，首次进入时预填到筛选表单。
const readInitialUserId = (): number | undefined => {
  if (typeof window === 'undefined') {
    return undefined;
  }
  const raw = new URLSearchParams(window.location.search).get('user_id');
  if (!raw) {
    return undefined;
  }
  const id = Number(raw);
  return Number.isInteger(id) && id > 0 ? id : undefined;
};

const PluginUserIntegralLogs: React.FC = () => {
  const [initialUserId] = useState<number | undefined>(readInitialUserId);

  return (
    <PageContainer>
      <PluginUserIntegralLogsTable initialUserId={initialUserId} />
    </PageContainer>
  );
};

export default PluginUserIntegralLogs;
