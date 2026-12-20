import { pluginAddUserIntegral } from '@/services';
import {
  ModalForm,
  ProFormDigit,
  ProFormInstance,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Alert, message } from 'antd';
import React, { useRef } from 'react';

export type IntegralFormProps = {
  onCancel: (flag?: boolean) => void;
  onSubmit: (flag?: boolean) => Promise<void>;
  open: boolean;
  user: any;
};

const IntegralForm: React.FC<IntegralFormProps> = (props) => {
  const formRef = useRef<ProFormInstance>();
  const intl = useIntl();

  const onSubmit = async (values: any) => {
    // 积分按整数记，单位就是“积分”（不是“分”），不能照搬余额那套乘以或除以 100 的换算。
    const amount = Number(values.amount);
    if (!Number.isInteger(amount) || amount === 0) {
      message.error(
        intl.formatMessage({ id: 'plugin.user.integral.amount.required' }),
      );
      return;
    }
    const remark = String(values.remark || '').trim();
    if (!remark) {
      message.error(
        intl.formatMessage({ id: 'plugin.user.integral.remark.required' }),
      );
      return;
    }
    const res = await pluginAddUserIntegral({
      user_id: props.user?.id,
      amount,
      remark,
    });
    if (res.code === 0) {
      message.success(
        res.msg || intl.formatMessage({ id: 'plugin.user.integral.success' }),
      );
      await props.onSubmit();
    } else {
      // 后端失败（如“积分不足”“用户不存在”）原样提示，弹窗保持打开以便修改。
      message.error(
        res.msg || intl.formatMessage({ id: 'plugin.user.integral.error' }),
      );
    }
  };

  return (
    <ModalForm
      width={600}
      title={intl.formatMessage({ id: 'plugin.user.change-integral' })}
      open={props.open}
      layout="horizontal"
      onOpenChange={(flag) => {
        if (!flag) {
          props.onCancel(flag);
        }
      }}
      formRef={formRef}
      // 只带确认身份与当前积分，不要把用户资料里的 remark 预填成“积分变更说明”。
      initialValues={{
        id: props.user?.id,
        user_name: props.user?.user_name,
        integral: props.user?.integral ?? 0,
        amount: undefined,
        remark: '',
      }}
      onFinish={async (values) => {
        await onSubmit(values);
      }}
    >
      <Alert message={intl.formatMessage({ id: 'plugin.user.integral.tips' })} />
      <ProFormText
        name="id"
        label={intl.formatMessage({ id: 'plugin.user.user-id' })}
        readonly
      />
      <ProFormText
        name="user_name"
        label={intl.formatMessage({ id: 'plugin.user.user-name' })}
        readonly
      />
      <ProFormDigit
        name="integral"
        label={intl.formatMessage({ id: 'plugin.user.integral-current' })}
        width="lg"
        fieldProps={{
          precision: 0,
        }}
        readonly
      />
      <ProFormDigit
        name="amount"
        label={intl.formatMessage({ id: 'plugin.user.integral-change' })}
        width="lg"
        rules={[
          {
            required: true,
            message: intl.formatMessage({
              id: 'plugin.user.integral.amount.required',
            }),
          },
          {
            validator: async (_, value) => {
              if (value === undefined || value === null || value === '') {
                return;
              }
              const amount = Number(value);
              if (!Number.isInteger(amount) || amount === 0) {
                throw new Error(
                  intl.formatMessage({
                    id: 'plugin.user.integral.amount.required',
                  }),
                );
              }
            },
          },
        ]}
        fieldProps={{
          precision: 0,
          step: 1,
          placeholder: intl.formatMessage({
            id: 'plugin.user.integral.amount.placeholder',
          }),
        }}
      />
      <ProFormTextArea
        name="remark"
        label={intl.formatMessage({ id: 'plugin.user.integral-remark' })}
        placeholder={intl.formatMessage({
          id: 'plugin.user.integral-remark.placeholder',
        })}
        rules={[
          {
            required: true,
            whitespace: true,
            message: intl.formatMessage({
              id: 'plugin.user.integral.remark.required',
            }),
          },
        ]}
        fieldProps={{
          rows: 3,
          maxLength: 250,
          showCount: true,
        }}
      />
    </ModalForm>
  );
};

export default IntegralForm;
