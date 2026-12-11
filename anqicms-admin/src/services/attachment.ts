import { get, post } from './tools';

export async function getAttachments(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/attachment/list',
    params,
    options,
  });
}

export async function uploadAttachment(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/upload',
    body,
    options,
  });
}

export async function scanUploadsAttachment(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/scan',
    body,
    options,
  });
}

export async function changeAttachmentName(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/edit',
    body,
    options,
  });
}

export async function deleteAttachment(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/delete',
    body,
    options,
  });
}

export async function getAttachmentCategories(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/attachment/category/list',
    params,
    options,
  });
}

export async function changeAttachmentCategory(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/category',
    body,
    options,
  });
}

export async function saveAttachmentCategory(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/category/detail',
    body,
    options,
  });
}

export async function deleteAttachmentCategory(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/category/delete',
    body,
    options,
  });
}

export async function addUrlToAttachment(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/addurl',
    body,
    options,
  });
}

export async function getAttachmentFolders(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/attachment/folders',
    params,
    options,
  });
}

export async function saveAttachmentFolder(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/folder/detail',
    body,
    options,
  });
}

export async function deleteAttachmentFolder(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/folder/delete',
    body,
    options,
  });
}

export async function changeAttachmentFolder(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/attachment/folder/change',
    body,
    options,
  });
}

