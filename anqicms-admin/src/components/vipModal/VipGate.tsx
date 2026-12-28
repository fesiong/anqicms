import { LockOutlined } from '@ant-design/icons';
import { FormattedMessage } from '@umijs/max';
import { Button, Card, Space, Typography } from 'antd';
import React from 'react';
import { useVipModal } from './index';

interface VipGateProps {
  /** 功能级 VIP 提示，同时作为购买弹窗顶部的说明 */
  tip: React.ReactNode | string;
  children: React.ReactNode;
}

/**
 * 整页 VIP 门禁：非 VIP 不挂载 children（因此不会触发页面数据请求），
 * 只展示 VIP 提示与购买入口；权限判定复用 useVipModal 的 isVip / checkVip / VipModal。
 */
const VipGate: React.FC<VipGateProps> = ({ tip, children }) => {
  const { isVip, checkVip, VipModal } = useVipModal();

  if (isVip) {
    return <>{children}</>;
  }

  return (
    <div className="mt-normal mb-normal">
      <Card>
        <Space direction="vertical" size={12}>
          <Typography.Text strong>
            <LockOutlined style={{ marginRight: 8 }} />
            {tip}
          </Typography.Text>
          <Typography.Text type="secondary">
            <FormattedMessage id="component.right-content.vip-tips" />
          </Typography.Text>
          <div>
            <Button type="primary" onClick={() => checkVip(() => {}, tip)}>
              <FormattedMessage id="component.right-content.order" />
            </Button>
          </div>
        </Space>
      </Card>
      <VipModal />
    </div>
  );
};

export default VipGate;
