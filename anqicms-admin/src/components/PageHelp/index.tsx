import { brand } from '@/oem/brand';
import { InfoCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import React from 'react';

export type PageHelpProps = {
  title?: React.ReactNode;
  description: React.ReactNode;
};

/**
 * 设置页页级说明：一行式（标题 + 一句话描述 + 「查看使用帮助」外链）。
 * 放在 NewContainer 内、ProForm 之外，不参与表单提交。
 */
const PageHelp: React.FC<PageHelpProps> = ({ title, description }) => {
  const intl = useIntl();
  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        flexWrap: 'wrap',
        gap: 8,
        marginBottom: 16,
        color: 'rgba(0, 0, 0, 0.65)',
      }}
    >
      <InfoCircleOutlined style={{ color: '#1677ff' }} />
      {title ? <strong>{title}</strong> : null}
      <span>{description}</span>
      <a href={`${brand.docs}/help`} target="_blank" rel="noreferrer">
        {intl.formatMessage({ id: 'component.page-help.link' })}
      </a>
    </div>
  );
};

export default PageHelp;
