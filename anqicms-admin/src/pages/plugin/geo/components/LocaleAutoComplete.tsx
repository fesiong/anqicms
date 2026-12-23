import { GEO_LOCALE_PRESETS } from '../utils';
import { AutoComplete } from 'antd';
import React from 'react';

type LocaleAutoCompleteProps = {
  value?: string;
  onChange?: (value: string) => void;
  style?: React.CSSProperties;
  placeholder?: string;
};

const LocaleAutoComplete: React.FC<LocaleAutoCompleteProps> = (props) => (
  <AutoComplete
    value={props.value}
    style={props.style}
    options={GEO_LOCALE_PRESETS}
    placeholder={props.placeholder || 'zh-CN'}
    filterOption={(inputValue, option) =>
      `${option?.value || ''} ${option?.label || ''}`
        .toLowerCase()
        .includes(inputValue.toLowerCase())
    }
    onChange={(v) => props.onChange?.(v)}
  />
);

export default LocaleAutoComplete;
