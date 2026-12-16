import { getRegions } from '@/services/place';
import { Select } from 'antd';
import React, { useEffect, useMemo, useRef, useState } from 'react';

export type RegionSearchSelectProps = {
  value?: any;
  onChange?: (value: any) => void;
  multiple?: boolean;
  status?: number;
  placeholder?: string;
  style?: React.CSSProperties;
  extraOption?: { value: any; label: string };
};

function regionLabel(region: any) {
  if (!region) {
    return '';
  }
  const name = region.name || `#${region.id}`;
  const path = region.merger_name || '';
  if (path && path !== name) {
    return `${name} (${path})`;
  }
  return name;
}

const RegionSearchSelect: React.FC<RegionSearchSelectProps> = (props) => {
  const { multiple = false, status = 1 } = props;
  const [options, setOptions] = useState<any[]>([]);
  const [known, setKnown] = useState<Record<string, any>>({});
  const [loading, setLoading] = useState<boolean>(false);
  const seqRef = useRef(0);
  const timerRef = useRef<any>(null);

  const remember = (list: any[]) => {
    if (!list || !list.length) return;
    setKnown((prev) => {
      const next = { ...prev };
      list.forEach((item) => {
        if (item && item.id) {
          next[String(item.id)] = item;
        }
      });
      return next;
    });
  };

  const fetchRegions = async (params: any) => {
    const seq = ++seqRef.current;
    setLoading(true);
    try {
      const res = await getRegions({ status, ...params });
      if (seq !== seqRef.current) return;
      const list = res.data || [];
      remember(list);
      setOptions(list);
    } finally {
      if (seq === seqRef.current) {
        setLoading(false);
      }
    }
  };

  useEffect(() => {
    fetchRegions({ parent_id: 0 });
    return () => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
      }
    };
  }, [status]);

  const handleSearch = (keyword: string) => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
    }
    const kw = (keyword || '').trim();
    timerRef.current = setTimeout(() => {
      if (kw) {
        fetchRegions({ keyword: kw });
      } else {
        fetchRegions({ parent_id: 0 });
      }
    }, 250);
  };

  const selectOptions = useMemo(() => {
    const map: Record<string, any> = {};
    options.forEach((item) => {
      if (item && item.id) {
        map[String(item.id)] = item;
      }
    });
    const currentIds = Array.isArray(props.value)
      ? props.value
      : props.value
        ? [props.value]
        : [];
    currentIds.forEach((id: any) => {
      const key = String(id);
      if (!map[key] && known[key]) {
        map[key] = known[key];
      }
    });
    const list = Object.values(map).map((item: any) => ({
      value: item.id,
      label: regionLabel(item),
    }));
    const extra = props.extraOption;
    if (
      extra &&
      props.value !== undefined &&
      props.value !== null &&
      props.value !== '' &&
      !map[String(props.value)]
    ) {
      list.unshift({ value: extra.value, label: extra.label });
    }
    return list;
  }, [options, known, props.value, props.extraOption]);

  return (
    <Select
      mode={multiple ? 'multiple' : undefined}
      showSearch
      allowClear
      filterOption={false}
      loading={loading}
      placeholder={props.placeholder}
      style={props.style}
      value={props.value}
      onChange={props.onChange}
      onSearch={handleSearch}
      options={selectOptions}
      optionFilterProp="label"
    />
  );
};

export default RegionSearchSelect;
