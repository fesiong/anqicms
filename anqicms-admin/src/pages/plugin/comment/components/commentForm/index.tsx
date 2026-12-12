import { pluginSaveComment } from '@/services/plugin/comment';
import {
  ModalForm,
  ProFormDigit,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import dayjs from 'dayjs';
import React from 'react';

export type CommentFormProps = {
  onCancel: (flag?: boolean) => void;
  onSubmit: (flag?: boolean) => Promise<void>;
  open: boolean;
  editingComment: any;
};

const CommentForm: React.FC<CommentFormProps> = (props) => {
  const intl = useIntl();
  const isCreate = !props.editingComment?.id;

  const onSubmit = async (values: any) => {
    await pluginSaveComment({
      ...props.editingComment,
      ...values,
      id: props.editingComment?.id || 0,
    });

    props.onSubmit();
  };

  return (
    <ModalForm
      width={600}
      title={
        isCreate
          ? intl.formatMessage({ id: 'plugin.comment.add' })
          : intl.formatMessage({ id: 'plugin.comment.edit' })
      }
      initialValues={
        isCreate
          ? { rating: 0, archive_id: undefined }
          : { ...props.editingComment }
      }
      open={props.open}
      //layout="horizontal"
      onOpenChange={(flag) => {
        if (!flag) {
          props.onCancel(flag);
        }
      }}
      onFinish={async (values) => {
        onSubmit(values);
      }}
    >
      {!isCreate && <ProFormText name="id" label="ID" disabled />}
      {isCreate && (
        <ProFormDigit
          name="archive_id"
          label={intl.formatMessage({ id: 'plugin.comment.archive-id' })}
          min={1}
          fieldProps={{ precision: 0 }}
          rules={[{ required: true }]}
        />
      )}
      {!isCreate && (
        <ProFormText
          name="item_title"
          label={intl.formatMessage({ id: 'plugin.comment.item-title' })}
          disabled
        />
      )}
      {!isCreate && (
        <ProFormText
          fieldProps={{
            value: dayjs(props.editingComment.created_time * 1000).format(
              'YYYY-MM-DD HH:mm:ss',
            ),
          }}
          label={intl.formatMessage({ id: 'plugin.comment.time' })}
          disabled
        />
      )}
      <ProFormText name="ip" label={intl.formatMessage({ id: 'plugin.comment.ip' })} />
      {props.editingComment.parent_id > 0 && props.editingComment.parent && (
        <ProFormTextArea
          name={['parent', 'content']}
          label={intl.formatMessage({ id: 'plugin.comment.parent' })}
        />
      )}
      {props.editingComment.user_id > 0 && (
        <ProFormText
          name="user_id"
          label={intl.formatMessage({ id: 'plugin.comment.user-id' })}
          disabled
        />
      )}
      <ProFormText
        name="user_name"
        label={intl.formatMessage({ id: 'plugin.comment.user-name' })}
        rules={isCreate ? [{ required: true }] : undefined}
      />
      <ProFormText
        name="email"
        label={intl.formatMessage({ id: 'plugin.comment.email' })}
      />
      <ProFormDigit
        name="rating"
        label={intl.formatMessage({ id: 'plugin.comment.rating' })}
        min={0}
        max={5}
        fieldProps={{ precision: 0 }}
        extra={intl.formatMessage({ id: 'plugin.comment.rating.tips' })}
      />
      <ProFormTextArea
        name="content"
        label={intl.formatMessage({ id: 'plugin.comment.content' })}
        rules={isCreate ? [{ required: true }] : undefined}
      />
    </ModalForm>
  );
};

export default CommentForm;
