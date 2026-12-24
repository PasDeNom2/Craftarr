import api from '../api';

export const getUpdateStatus = () => api.get('/update').then(r => r.data);
export const checkUpdate = () => api.post('/update/check').then(r => r.data);
export const startUpdate = () => api.post('/update/start').then(r => r.data);
