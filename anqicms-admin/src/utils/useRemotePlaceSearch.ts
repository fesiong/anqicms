import { getPlaces } from '@/services/place';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  buildPlaceLookupParams,
  buildPlaceSearchParams,
  mergeSelectedPlace,
  PlaceSearchRecord,
} from './placeSearch';

const SEARCH_DEBOUNCE_MS = 300;

export function useRemotePlaceSearch(enabled = true) {
  const [places, setPlaces] = useState<PlaceSearchRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<PlaceSearchRecord | null>(null);
  const selectedRef = useRef<PlaceSearchRecord | null>(null);
  const seqRef = useRef(0);
  const timerRef = useRef<any>(null);

  const rememberSelected = useCallback((place?: PlaceSearchRecord | null) => {
    selectedRef.current = place || null;
    setSelected(place || null);
  }, []);

  const load = useCallback(async (keyword = '') => {
    const seq = ++seqRef.current;
    setLoading(true);
    try {
      const res = await getPlaces(buildPlaceSearchParams(keyword));
      if (seq !== seqRef.current) {
        return;
      }
      setPlaces(mergeSelectedPlace(res.data || [], selectedRef.current));
      setLoading(false);
    } catch (e) {
      if (seq === seqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  const search = useCallback(
    (keyword = '') => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
      }
      timerRef.current = setTimeout(() => {
        timerRef.current = null;
        load(keyword);
      }, SEARCH_DEBOUNCE_MS);
    },
    [load],
  );

  const loadSelected = useCallback(async (placeId: number) => {
    if (!placeId || placeId <= 0) {
      rememberSelected(null);
      return;
    }
    try {
      const res = await getPlaces(buildPlaceLookupParams(placeId));
      const place = Array.isArray(res.data) ? res.data[0] : null;
      if (!place) {
        return;
      }
      rememberSelected(place);
      setPlaces((prev) => mergeSelectedPlace(prev, place));
    } catch (e) {
      // 回显失败不影响表单提交，下拉里仍可重新搜索选择。
    }
  }, [rememberSelected]);

  useEffect(() => {
    if (enabled) {
      load('');
    }
    return () => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      seqRef.current++;
    };
  }, [enabled, load]);

  return {
    places,
    loading,
    selected,
    rememberSelected,
    loadSelected,
    load,
    search,
  };
}
