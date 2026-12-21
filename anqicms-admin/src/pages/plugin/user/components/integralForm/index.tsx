import { pluginAddUserIntegral } from '@/services';
import { pluginFreezeUserIntegral } from '@/services';
import {
  ModalForm,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Alert, message } from 'antd';
import React, { useRef, useState } from 'react';

export type IntegralFormProps = {
  onCancel: (flag?: boolean) => void;
  onSubmit: (flag?: boolean) => Promise<void>;
  open: boolean;
  user: any;
};

const IntegralForm: React.FC<IntegralFormProps> = (props) => {
  const formRef = useRef<ProFormInstance>();
  const intl = useIntl();
  // 操作类型：adjust=调整积分（默认）、freeze=冻结积分、unfreeze=解冻积分。
  const [operation, setOperation] = useState<string>('adjust');

  const currentIntegral = Number(props.user?.integral ?? 0);
  const frozenIntegral = Number(props.user?.frozen_integral ?? 0);
  const availableIntegral = currentIntegral - frozenIntegral;

  const onSubmit = async (values: any) => {
    // 积分按整数记，单位就是“积分”（不是“分”），不能照搬余额那套乘以或除以 100 的换算。
    const operationType = values.operation || 'adjust';
    const rawAmount = Number(values.amount);
    if (!Number.isInteger(rawAmount) || rawAmount === 0) {
      message.error(
        intl.formatMessage({ id: 'plugin.user.integral.amount.required' }),
      );
      return;
    }
    if (operationType !== 'adjust' && rawAmount < 0) {
      message.error(
        intl.formatMessage({
          id: 'plugin.user.integral.freeze.amount.required',
        }),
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
    let res: any;
    if (operationType === 'freeze') {
      // 冻结：后端约定 amount 正数表示冻结。
      res = await pluginFreezeUserIntegral({
        user_id: props.user?.id,
        amount: Math.abs(rawAmount),
        remark,
      });
    } else if (operationType === 'unfreeze') {
      // 解冻：后端约定 amount 负数表示解冻。
      res = await pluginFreezeUserIntegral({
        user_id: props.user?.id,
        amount: -Math.abs(rawAmount),
        remark,
      });
    } else {
      // 调整：amount 正数增加、负数扣减，保持原有语义。
      const amount = rawAmount;
      res = await pluginAddUserIntegral({
        user_id: props.user?.id,
        amount,
        remark,
      });
    }
    if (res.code === 0) {
      message.success(
        res.msg || intl.formatMessage({ id: 'plugin.user.integral.success' }),
      );
      await props.onSubmit();
    } else {
      // 后端失败（如“积分不足”“超出积分上限”“冻结积分不足”）原样提示，弹窗保持打开以便修改。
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
        integral: currentIntegral,
        frozen_integral: frozenIntegral,
        available_integral: availableIntegral,
        operation: 'adjust',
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
        name="frozen_integral"
        label={intl.formatMessage({ id: 'plugin.user.integral-frozen' })}
        width="lg"
        fieldProps={{
          precision: 0,
        }}
        readonly
      />
      <ProFormDigit
        name="available_integral"
        label={intl.formatMessage({ id: 'plugin.user.integral-available' })}
        width="lg"
        fieldProps={{
          precision: 0,
        }}
        readonly
      />
      <ProFormRadio.Group
        name="operation"
        label={intl.formatMessage({ id: 'plugin.user.integral-operation' })}
        options={[
          {
            label: intl.formatMessage({
              id: 'plugin.user.integral-operation.adjust',
            }),
            value: 'adjust',
          },
          {
            label: intl.formatMessage({
              id: 'plugin.user.integral-operation.freeze',
            }),
            value: 'freeze',
          },
          {
            label: intl.formatMessage({
              id: 'plugin.user.integral-operation.unfreeze',
            }),
            value: 'unfreeze',
          },
        ]}
        fieldProps={{
          onChange: (e: any) => {
            const next = e?.target?.value || 'adjust';
            setOperation(next);
            formRef.current?.setFieldsValue({ amount: undefined });
          },
        }}
      />
      <ProFormDigit
        name="amount"
        label={intl.formatMessage({
          id:
            operation === 'adjust'
              ? 'plugin.user.integral-change'
              : 'plugin.user.integral.freeze-amount',
        })}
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
              if (operation !== 'adjust' && amount < 0) {
                throw new Error(
                  intl.formatMessage({
                    id: 'plugin.user.integral.freeze.amount.required',
                  }),
                );
              }
            },
          },
        ]}
        fieldProps={{
          precision: 0,
          step: 1,
          min: operation === 'adjust' ? undefined : 1,
          placeholder: intl.formatMessage({
            id:
              operation === 'adjust'
                ? 'plugin.user.integral.amount.placeholder'
                : 'plugin.user.integral.freeze.amount.placeholder',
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
