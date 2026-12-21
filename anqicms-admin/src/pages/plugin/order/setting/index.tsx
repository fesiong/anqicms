import { pluginGetOrderSetting, pluginSaveOrderSetting } from '@/services';
import {
  ModalForm,
  ProFormCheckbox,
  ProFormDigit,
  ProFormRadio,
  ProFormSelect,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { message } from 'antd';
import React, { useState } from 'react';

export type OrderSettingProps = {
  onCancel: (flag?: boolean) => void;
  children?: React.ReactNode;
};

const OrderSetting: React.FC<OrderSettingProps> = (props) => {
  const [visible, setVisible] = useState<boolean>(false);
  const intl = useIntl();

  const handleSaveSetting = async (values: any) => {
    const res = await pluginSaveOrderSetting(values);

    if (res.code === 0) {
      message.success(res.msg);
      setVisible(false);
    } else {
      message.error(res.msg);
    }
  };

  return (
    <>
      <div
        onClick={() => {
          setVisible(!visible);
        }}
      >
        {props.children}
      </div>
      <ModalForm
        width={600}
        title={intl.formatMessage({ id: 'plugin.order.setting' })}
        open={visible}
        // modalProps={{
        //   onCancel: () => {
        //     setVisible(false);
        //   },
        // }}
        onOpenChange={(flag) => {
          setVisible(flag);
        }}
        request={async () => {
          const res = await pluginGetOrderSetting();
          const data = res.data || {};
          // 后端 integral_price 以分为单位存储，表单按元展示。
          return {
            ...data,
            integral_price: (Number(data.integral_price) || 0) / 100,
          };
        }}
        layout="horizontal"
        onFinish={async (values) => {
          // 表单按元填写，提交前换算回分；其余字段原样提交。
          const payload = {
            ...values,
            integral_price: Math.round(
              Number(values.integral_price || 0) * 100,
            ),
          };
          await handleSaveSetting(payload);
        }}
      >
        <ProFormCheckbox
          name="no_need_login"
          label={intl.formatMessage({
            id: 'plugin.order.setting.no-need-login',
          })}
          extra={intl.formatMessage({
            id: 'plugin.order.setting.no-need-login.description',
          })}
        >
          {intl.formatMessage({
            id: 'plugin.order.setting.no-need-login',
          })}
        </ProFormCheckbox>
        <ProFormRadio.Group
          name="no_process"
          label={intl.formatMessage({ id: 'plugin.order.setting.progress' })}
          options={[
            {
              label: intl.formatMessage({
                id: 'plugin.order.setting.progress.yes',
              }),
              value: false,
            },
            {
              label: intl.formatMessage({
                id: 'plugin.order.setting.progress.no',
              }),
              value: true,
            },
          ]}
          extra={intl.formatMessage({
            id: 'plugin.order.setting.progress.description',
          })}
        />
        <ProFormDigit
          label={intl.formatMessage({ id: 'plugin.order.setting.auto-finish' })}
          name="auto_finish_day"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.auto-finish.placeholder',
          })}
          fieldProps={{
            precision: 0,
            addonAfter: intl.formatMessage({
              id: 'plugin.order.setting.auto-finish.suffix',
            }),
          }}
        />
        <ProFormDigit
          label={intl.formatMessage({ id: 'plugin.order.setting.auto-close' })}
          name="auto_close_minute"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.auto-close.description',
          })}
          fieldProps={{
            precision: 0,
            addonAfter: intl.formatMessage({
              id: 'plugin.order.setting.auto-close.suffix',
            }),
          }}
        />
        <ProFormDigit
          label={intl.formatMessage({
            id: 'plugin.order.setting.seller-percent',
          })}
          name="seller_percent"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.seller-percent.description',
          })}
          fieldProps={{ precision: 0, addonAfter: '%' }}
        />
        <ProFormSelect
          label={intl.formatMessage({
            id: 'plugin.order.setting.express-companies',
          })}
          name="express_companies"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.express-companies.description',
          })}
          fieldProps={{
            mode: 'tags',
            tokenSeparators: [',', '\n'],
          }}
        />
        <ProFormDigit
          label={intl.formatMessage({
            id: 'plugin.order.setting.integral-price',
          })}
          name="integral_price"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.integral-price.description',
          })}
          fieldProps={{ precision: 0, min: 0, addonAfter: '¥' }}
        />
        <ProFormDigit
          label={intl.formatMessage({
            id: 'plugin.order.setting.integral-quantity',
          })}
          name="integral_quantity"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.integral-quantity.description',
          })}
          fieldProps={{ precision: 0, min: 0 }}
        />
        <ProFormDigit
          label={intl.formatMessage({
            id: 'plugin.order.setting.finish-integral',
          })}
          name="finish_integral"
          extra={intl.formatMessage({
            id: 'plugin.order.setting.finish-integral.description',
          })}
          fieldProps={{ precision: 0, min: 0 }}
        />
      </ModalForm>
    </>
  );
};

export default OrderSetting;
