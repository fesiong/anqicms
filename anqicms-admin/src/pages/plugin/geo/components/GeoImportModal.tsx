import type { GeoImportResult } from '@/services';
import { useIntl } from '@umijs/max';
import { Button, Modal, Space, Table, Tag, Upload, message } from 'antd';
import React, { useEffect, useState } from 'react';

export type GeoImportModalProps = {
  open: boolean;
  title: string;
  onClose: () => void;
  onUpload: (file: File) => Promise<{
    code: number;
    msg: string;
    data?: GeoImportResult;
  }>;
};

const GeoImportModal: React.FC<GeoImportModalProps> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [uploading, setUploading] = useState<boolean>(false);
  const [result, setResult] = useState<GeoImportResult | null>(null);

  useEffect(() => {
    if (props.open) {
      setResult(null);
      setUploading(false);
    }
  }, [props.open]);

  const handleUpload = async (e: any) => {
    const file: File = e.file;
    if (!file) return;
    setUploading(true);
    try {
      const res = await props.onUpload(file);
      if (res.code !== 0) {
        message.error(res.msg || t('plugin.geo.common.importFailed'));
        if (res.data) setResult(res.data);
        return;
      }
      if (res.data) setResult(res.data);
      message.success(res.msg || t('plugin.geo.common.importSuccess'));
    } finally {
      setUploading(false);
    }
  };

  const statItems = result
    ? [
        {
          label: t('plugin.geo.question.importTotal'),
          value: result.total,
          color: 'default',
        },
        {
          label: t('plugin.geo.question.importCreated'),
          value: result.created,
          color: 'green',
        },
        {
          label: t('plugin.geo.question.importDuplicate'),
          value: result.duplicate,
          color: 'orange',
        },
        {
          label: t('plugin.geo.question.importInvalid'),
          value: result.invalid,
          color: 'red',
        },
      ]
    : [];

  const errorColumns = [
    {
      title: t('plugin.geo.question.errorRow'),
      dataIndex: 'row',
      width: 80,
    },
    {
      title: t('plugin.geo.question.errorField'),
      dataIndex: 'field',
      width: 140,
    },
    {
      title: t('plugin.geo.question.errorMessage'),
      dataIndex: 'message',
    },
  ];

  return (
    <Modal
      title={props.title}
      open={props.open}
      onCancel={props.onClose}
      footer={
        <Space style={{ float: 'right' }}>
          <Button onClick={props.onClose}>
            {t('plugin.geo.common.cancel')}
          </Button>
        </Space>
      }
    >
      <Space direction="vertical" style={{ width: '100%' }}>
        <Upload
          name="file"
          accept=".csv"
          showUploadList={false}
          customRequest={handleUpload}
          disabled={uploading}
        >
          <Button type="primary" loading={uploading}>
            {t('plugin.geo.common.import')}
          </Button>
        </Upload>

        {result ? (
          <Space wrap size={16}>
            {statItems.map((item) => (
              <Tag key={item.label} color={item.color}>
                {item.label}: {item.value}
              </Tag>
            ))}
          </Space>
        ) : null}

        {result && result.errors && result.errors.length > 0 ? (
          <Table
            size="small"
            rowKey={(row) => `${row.row}-${row.field}`}
            pagination={false}
            scroll={{ y: 220 }}
            dataSource={result.errors}
            columns={errorColumns}
          />
        ) : null}
      </Space>
    </Modal>
  );
};

export default GeoImportModal;
